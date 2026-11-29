package bot

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/disgoorg/disgo/bot"
	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/events"
	"github.com/disgoorg/disgo/gateway"
 "github.com/disgoorg/disgo/handler"
	"github.com/disgoorg/disgo/voice"
	"github.com/disgoorg/snowflake/v2"
	"github.com/sealbro/go-discord-caller/internal/ally"
	"github.com/sealbro/go-discord-caller/internal/dave"
	"github.com/sealbro/go-discord-caller/internal/guild"
	"github.com/sealbro/go-discord-caller/internal/manager"
	"github.com/sealbro/go-discord-caller/internal/pool"
	"github.com/sealbro/go-discord-caller/internal/telemetry"
	"go.opentelemetry.io/otel/metric"
)

// A legacy binding uses an explicit capture role. A self-service binding uses
// the administrator-designated, visibly labelled live voice channel instead.
type networkBinding struct {
	guildID, channelID, roleID snowflake.ID
	capture bool
 selfService bool
 registry *networkPartnerRegistry
 commands *networkCommandState
 legacyCommands *networkCommandState
}

func parseNetworkBindings(raw string, capture bool) ([]networkBinding, error) {
	var out []networkBinding
	seen := map[snowflake.ID]bool{}
	want := 2
	if capture { want = 3 }
	for _, entry := range strings.Split(raw, ",") {
		if strings.TrimSpace(entry) == "" { continue }
		parts := strings.Split(entry, ":")
		if len(parts) != want { return nil, fmt.Errorf("invalid network binding format") }
		ids := make([]snowflake.ID, want)
		for i, part := range parts {
			id, err := snowflake.Parse(strings.TrimSpace(part))
			if err != nil || id == 0 { return nil, fmt.Errorf("invalid network binding ID") }
			ids[i] = id
		}
		if seen[ids[0]] { return nil, fmt.Errorf("duplicate network guild binding") }
		seen[ids[0]] = true
		b := networkBinding{guildID: ids[0], channelID: ids[1], capture: capture}
		if capture {
			b.roleID = ids[2]
			if b.roleID == b.guildID { return nil, fmt.Errorf("@everyone cannot be a capture role") }
		}
		out = append(out, b)
	}
	return out, nil
}

func validateNetworkBindings(calls, echoes []networkBinding) error {
	if len(calls) == 0 || len(echoes) == 0 { return fmt.Errorf("at least one approved capture and echo channel required") }
	for _, a := range calls {
		for _, b := range echoes {
			if a.channelID == b.channelID { return fmt.Errorf("capture and echo must use different channels") }
		}
	}
	return nil
}

// Check the actual Discord state for every admitted frame. A missing cache
// entry, bot account, wrong role, or channel move fails closed.
func (b networkBinding) connected(c *bot.Client, botID snowflake.ID) bool {
	state, ok := c.Caches.VoiceState(b.guildID, botID)
	return ok && state.ChannelID != nil && *state.ChannelID == b.channelID && b.registered(c)
}

func (b networkBinding) allow(c *bot.Client, botID, userID snowflake.ID) bool {
	if userID == botID || !b.connected(c, botID) { return false }
	member, ok := c.Caches.Member(b.guildID, userID)
	if !ok || member.User.Bot || (b.commands == nil && !b.selfService && !slices.Contains(member.RoleIDs, b.roleID)) { return false }
	if b.commands != nil && !b.commands.speaker(b.guildID,b.channelID,userID) { return false }
 state, ok := c.Caches.VoiceState(b.guildID, userID)
	return ok && state.ChannelID != nil && *state.ChannelID == b.channelID
}

// Each approved endpoint runs independently. No /join, /start, or relay code.
// A lost or displaced connection is detached before rejoining the fixed
// channel. A fresh voice gateway Ready rebuilds the audio attachment.
func runNetworkEndpoint(ctx context.Context, c *bot.Client, botID snowflake.ID, b networkBinding, n *ally.Network, metrics *telemetry.Metrics) {
	gv := pool.NewGuildVoice(c.VoiceManager, b.channelID).ForBot(botID)
	var stop func()
	var current voice.Conn
	reconnect := make(chan struct{}, 1)
	detach := func() {
		if stop != nil { stop(); stop = nil }
		current = nil
		leaveCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		gv.Leave(leaveCtx, b.guildID)
	}
	defer detach()
	attach := func(conn voice.Conn) error {
		if b.capture {
			var err error
			stop, err = manager.AttachCallAuthorized(ctx, conn, n, metrics.ForGuild(ctx, b.guildID), botID, func(userID snowflake.ID) bool {
				return ctx.Err() == nil && b.allow(c, botID, userID)
			}, func() bool {
                return ctx.Err() == nil && b.connected(c, botID)
            })
			return err
		}
		var err error
		stop, err = manager.AttachEchoAuthorized(ctx, conn, n, metrics.ForGuild(ctx, b.guildID), func() bool {
			return ctx.Err() == nil && b.connected(c, botID)
		})
		return err
	}
	check := func() {
		if ctx.Err() != nil { return }
		channel, exists := c.Caches.Channel(b.channelID)
		member, known := c.Caches.Member(b.guildID, botID)
		if !exists || !known || channel.Type() != discord.ChannelTypeGuildVoice || !b.registered(c) {
			if current != nil { detach() }
			return
		}
		perms := c.Caches.MemberPermissionsInChannel(channel, member)
		required := discord.PermissionViewChannel | discord.PermissionConnect
		if !b.capture { required |= discord.PermissionSpeak }
		if !perms.Has(required) {
			if current != nil { detach() }
			return
		}
		if current != nil && b.connected(c, botID) && c.VoiceManager.GetConn(b.guildID) == current { return }
		if current != nil { detach() }
		joinCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
		conn, err := gv.Join(joinCtx, b.guildID)
		cancel()
		if err != nil || conn == nil {
			slog.Warn("network endpoint join failed", "guild", b.guildID.String(), "capture", b.capture)
			return
		}
		current = conn
		if err := attach(conn); err != nil {
			slog.Warn("network audio attachment failed", "guild", b.guildID.String(), "capture", b.capture)
			detach()
			return
		}
		pool.OnVoiceReady(conn, func() {
			select { case reconnect <- struct{}{}: default: }
		})
		slog.Info("network endpoint connected", "guild", b.guildID.String(), "channel", b.channelID.String(), "capture", b.capture)
	}
	ticker := time.NewTicker(5*time.Second)
	defer ticker.Stop()
	check()
	for {
		select {
		case <-ctx.Done(): return
		case <-ticker.C: check()
		case <-reconnect:
			if current == nil { continue }
			// Full rejoin instead of reusing a stale DAVE audio pipeline.
			detach()
			check()
		}
	}
}

// RunNetwork runs the two separate Discord applications on one persistent
// process. Their audio distributor is shared; no audio is written to disk.
func RunNetwork(ctx context.Context, callToken, echoToken string, meter metric.Meter) error {
	callID, callOK := guild.BotUserID(callToken)
	echoID, echoOK := guild.BotUserID(echoToken)
	if !callOK || !echoOK || callID == echoID { return fmt.Errorf("two distinct valid bot tokens required") }
	calls, err := parseNetworkBindings(os.Getenv("NETWORK_CAPTURE_CHANNELS"), true)
	if err != nil { return err }
	echoes, err := parseNetworkBindings(os.Getenv("NETWORK_ECHO_CHANNELS"), false)
	if err != nil { return err }
	approved, err := parseSelfServiceGuilds(os.Getenv("NETWORK_SELF_SERVICE_GUILD_IDS"))
 if err != nil { return err }
 for _, a := range calls { for _, b := range echoes { if a.channelID == b.channelID { return fmt.Errorf("capture and echo must use different channels") } } }
 path := os.Getenv("STORE_PATH")
 if path == "" { path = "store.yaml" }
 registry, err := openNetworkPartnerRegistry(path+".network-partners.json", approved)
 if err != nil { return fmt.Errorf("open partner registry: %w",err) }
 legacyGuilds := make(map[snowflake.ID]bool)
 for _, b := range calls { legacyGuilds[b.guildID] = true }
 for _, b := range echoes { legacyGuilds[b.guildID] = true }

 commands, err := openNetworkCommandState(path+".network-channels.json", registry, legacyGuilds, calls, echoes)
 if err != nil {return fmt.Errorf("open voice channel state: %w",err)}
	metrics, err := telemetry.NewMetrics(meter)
	if err != nil { return err }
	n := ally.NewNetworkWithLocalRelay()
	runCtx, cancel := context.WithCancel(ctx)
 stopControl := startNetworkPartnerControl(runCtx, registry, legacyGuilds)
 defer stopControl()
	var wg sync.WaitGroup
	var clients []*bot.Client
	defer func() {
		cancel()
		wg.Wait()
		for _, c := range clients {
			closeCtx, done := context.WithTimeout(context.Background(), 5*time.Second)
			c.Close(closeCtx)
			done()
		}
		pool.CloseAllAudioSenders()
	}()
	for _, spec := range []struct {
		token string
		id snowflake.ID
		bindings []networkBinding
  capture bool
	}{{callToken, callID, calls, true}, {echoToken, echoID, echoes, false}} {
		router := handler.New()
  stats := dave.NewStats()
		stalls := dave.NewEncryptStalls()
		c, err := NewOwnerClient(spec.token, stats, stalls, bot.WithGatewayConfigOpts(gateway.WithIntents(gateway.IntentGuilds, gateway.IntentGuildMembers, gateway.IntentGuildVoiceStates)), bot.WithEventListeners(router))
		if err != nil { return fmt.Errorf("network Discord client initialization failed") }
		clients = append(clients, c)
  registerNetworkCommands(router,c,spec.id,spec.capture,commands)
  c.AddEventListeners(bot.NewListenerFunc(func(e *events.GuildVoiceLeave){commands.removeSpeaker(e.VoiceState.GuildID,e.Member.User.ID)}),bot.NewListenerFunc(func(e *events.GuildVoiceMove){commands.removeSpeaker(e.VoiceState.GuildID,e.Member.User.ID)}))
		// Keep the role cache current for humans in the live voice channel.
		c.AddEventListeners(
			bot.NewListenerFunc(func(e *events.GuildVoiceJoin) { c.Caches.MemberCache().Put(e.VoiceState.GuildID, e.Member.User.ID, e.Member) }),
			bot.NewListenerFunc(func(e *events.GuildMemberUpdate) { c.Caches.MemberCache().Put(e.GuildID, e.Member.User.ID, e.Member) }),
		)
		if err := c.OpenGateway(runCtx); err != nil { return fmt.Errorf("network Discord gateway connection failed") }
		if _, err := c.Rest.SetGlobalCommands(c.ApplicationID, buildNetworkCommands(spec.capture)); err != nil { return fmt.Errorf("network command registration failed") }
		wg.Add(1)
  go func() { defer wg.Done(); reconcileNetworkEndpoints(runCtx, c, spec.id, spec.capture, spec.bindings, registry, commands, n, metrics) }()
	}
	<-ctx.Done()
	return nil
}
