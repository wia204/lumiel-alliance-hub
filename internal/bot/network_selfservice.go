package bot

import (
 "context"
 "fmt"
 "strings"
 "time"

 "github.com/disgoorg/disgo/bot"
 "github.com/disgoorg/disgo/discord"
 "github.com/disgoorg/snowflake/v2"
 "github.com/sealbro/go-discord-caller/internal/ally"
 "github.com/sealbro/go-discord-caller/internal/telemetry"
)

// Discord persists channel names across service restarts. Only exact, distinct
// labels in explicitly admitted guilds count as registration. A channel can
// be disabled by renaming or deleting it. Never guess from a general voice room.
const captureChannelName = "Schlachtruf - LIVE an die Allianz"
const echoChannelName = "Schlachtecho - Allianz LIVE"

func networkChannelName(capture bool) string {
 if capture { return captureChannelName }
 return echoChannelName
}

func parseSelfServiceGuilds(raw string) (map[snowflake.ID]bool, error) {
 result := make(map[snowflake.ID]bool)
 for _, item := range strings.Split(raw, ",") {
  item = strings.TrimSpace(item)
  if item == "" { continue }
  id, err := snowflake.Parse(item)
  if err != nil || id == 0 { return nil, fmt.Errorf("invalid self-service guild ID") }
  result[id] = true
 }
 return result, nil
}

func isNetworkChannel(channel discord.GuildChannel, capture bool) bool {
 return channel.Type() == discord.ChannelTypeGuildVoice &&
  strings.EqualFold(strings.TrimSpace(channel.Name()), networkChannelName(capture))
}

// No arbitrary selection when an administrator accidentally creates two
// matching channels. In that case both remain disconnected until corrected.
func uniqueNetworkChannel(ids []snowflake.ID) (snowflake.ID, bool) {
 if len(ids) != 1 || ids[0] == 0 { return 0, false }
 return ids[0], true
}

func discoverNetworkBinding(c *bot.Client, guildID snowflake.ID, capture bool) (networkBinding, bool) {
 if _, ok := c.Caches.Guild(guildID); !ok || c.Caches.IsGuildUnready(guildID) || c.Caches.IsGuildUnavailable(guildID) {
  return networkBinding{}, false
 }
 var ids []snowflake.ID
 for ch := range c.Caches.ChannelsForGuild(guildID) {
  if isNetworkChannel(ch, capture) { ids = append(ids, ch.ID()) }
 }
 id, ok := uniqueNetworkChannel(ids)
 return networkBinding{guildID:guildID, channelID:id, capture:capture, selfService:true}, ok
}

func (b networkBinding) registered(c *bot.Client) bool {
 if b.legacyCommands != nil && b.legacyCommands.overridden(b.guildID,b.capture){return false}
 if b.commands != nil {
  if !b.commands.bound(b.guildID,b.capture,b.channelID)||c.Caches.IsGuildUnready(b.guildID)||c.Caches.IsGuildUnavailable(b.guildID){return false}
  if _,ok:=c.Caches.Guild(b.guildID);!ok{return false}
  ch,ok:=c.Caches.Channel(b.channelID)
  return ok&&ch.GuildID()==b.guildID&&ch.Type()==discord.ChannelTypeGuildVoice
 }
 if b.registry != nil && !b.registry.allows(b.guildID,b.selfService) { return false }
 if !b.selfService { return true }
 // Verify the live label and guild on each frame; renamed/deleted channels
 // cannot keep transmitting while the reconciliation worker shuts down.
 if _, ok := c.Caches.Guild(b.guildID); !ok { return false }
 ch, ok := c.Caches.Channel(b.channelID)
 return ok && ch.GuildID() == b.guildID && isNetworkChannel(ch, b.capture) &&
  !c.Caches.IsGuildUnready(b.guildID) && !c.Caches.IsGuildUnavailable(b.guildID)
}

type endpointWorker struct {
 binding networkBinding
 cancel context.CancelFunc
 done chan struct{}
}

// One supervisor per application. Only its workers can attach audio.
// Stop and await a replaced worker before joining a different channel in
// the same guild; otherwise the old worker's deferred leave could eject it.
func reconcileNetworkEndpoints(ctx context.Context, c *bot.Client, botID snowflake.ID, capture bool, legacy []networkBinding, registry *networkPartnerRegistry, commands *networkCommandState, n *ally.Network, metrics *telemetry.Metrics) {
 running := make(map[snowflake.ID]endpointWorker)
 stop := func(id snowflake.ID, w endpointWorker) {
  w.cancel()
  <-w.done
  delete(running, id)
 }
 defer func() {
  for _, w := range running { w.cancel() }
  for _, w := range running { <-w.done }
 }()
 reconcile := func() {
  desired := make(map[snowflake.ID]networkBinding)
  decisions := registry.snapshot()
  for _, b := range legacy {
   // Explicit approval or revocation supersedes the old fixed binding.
   // Removing a marked room must never revert to a legacy capture.
   if _, decided := decisions[b.guildID]; !decided && !commands.overridden(b.guildID,capture) {
    b.registry = registry
    b.legacyCommands=commands
    desired[b.guildID] = b
   }
  }
  for id, ch := range commands.active(capture) {
   if ch == 0 { continue }
   desired[id] = networkBinding{guildID:id,channelID:ch,capture:capture,commands:commands}
  }
  for id, w := range running {
   if b, ok := desired[id]; !ok || b != w.binding { stop(id, w) }
  }
  for id, b := range desired {
   if _, ok := running[id]; ok { continue }
   if ctx.Err() != nil { return }
   workerCtx, cancel := context.WithCancel(ctx)
   done := make(chan struct{})
   running[id] = endpointWorker{b,cancel,done}
   go func(binding networkBinding) {
    defer close(done)
    runNetworkEndpoint(workerCtx, c, botID, binding, n, metrics)
   }(b)
  }
 }
 ticker := time.NewTicker(5*time.Second)
 defer ticker.Stop()
 reconcile()
 for {
  select {
  case <-ctx.Done(): return
  case <-ticker.C: reconcile()
  }
 }
}
