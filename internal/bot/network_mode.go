package bot

import (
 "context"
 "fmt"
 "log/slog"
 "os"
 "strings"
 "sync"
 "time"

 "github.com/disgoorg/disgo/bot"
 "github.com/disgoorg/disgo/discord"
 "github.com/disgoorg/disgo/handler"
 "github.com/disgoorg/snowflake/v2"
 "github.com/sealbro/go-discord-caller/internal/ally"
 "github.com/sealbro/go-discord-caller/internal/manager"
 "github.com/sealbro/go-discord-caller/internal/pool"
 "github.com/sealbro/go-discord-caller/internal/telemetry"
)

// Experimental mode: explicitly authorized test guilds only. Production
// self-service authorization will replace this bootstrap allowlist.
type networkMode struct {
 mu sync.Mutex
 network *ally.Network
 lifecycle *manager.NetworkLifecycle
 metrics *telemetry.Metrics
 captureGuilds map[snowflake.ID]bool
 echoGuilds map[snowflake.ID]bool
 ctx context.Context
}

func newNetworkMode(metrics *telemetry.Metrics)(*networkMode,error){
 n:= &networkMode{network:ally.NewNetwork(),lifecycle:manager.NewNetworkLifecycle(),metrics:metrics,captureGuilds:make(map[snowflake.ID]bool),echoGuilds:make(map[snowflake.ID]bool)}
 for key,target:=range map[string]map[snowflake.ID]bool{"NETWORK_CAPTURE_GUILDS":n.captureGuilds,"NETWORK_ECHO_GUILDS":n.echoGuilds}{
  for _,raw:=range strings.Split(os.Getenv(key),","){
   raw=strings.TrimSpace(raw)
   if raw==""{continue}
   id,err:=snowflake.Parse(raw)
   if err!=nil||id==0{return nil,fmt.Errorf("invalid %s",key)}
   target[id]=true
  }
 }
 if len(n.captureGuilds)==0||len(n.echoGuilds)==0{return nil,fmt.Errorf("network mode requires explicit capture and echo guilds")}
 return n,nil
}

func(n *networkMode) allowed(gid snowflake.ID,capture bool)bool{
 if capture{return n.captureGuilds[gid]}
 return n.echoGuilds[gid]
}

func networkCommands()[]discord.ApplicationCommandCreate{
 guildOnly:=[]discord.InteractionContextType{discord.InteractionContextTypeGuild}
 return []discord.ApplicationCommandCreate{
  discord.SlashCommandCreate{Name:"join",Description:"Bot in deinen Sprachkanal holen und aktivieren",Contexts:guildOnly},
  discord.SlashCommandCreate{Name:"leave",Description:"Bot trennen und Übertragung beenden",Contexts:guildOnly},
 }
}

func(n *networkMode) register(client *bot.Client,router handler.Router,capture bool){
 router.SlashCommand("/join",func(_ discord.SlashCommandInteractionData,e *handler.CommandEvent)error{
  gid:=e.GuildID()
  member:=e.Member()
  if gid==nil||member==nil||!member.Permissions.Has(discord.PermissionManageGuild)||!n.allowed(*gid,capture){return e.CreateMessage(ephemeral("Dieser Server oder Benutzer ist nicht freigegeben."))}
  var ch snowflake.ID
  for vs:=range client.Caches.VoiceStates(*gid){
   if vs.UserID==member.Member.User.ID&&vs.ChannelID!=nil{ch=*vs.ChannelID;break}
  }
  if ch==0{return e.CreateMessage(ephemeral("Bitte zuerst einen Sprachkanal betreten."))}
  // Do not start capture unless the administrator acknowledges the live relay.
  if capture{return e.CreateMessage(ephemeral("Aufnahme benötigt eine bestätigte Kanal- und Teilnehmerfreigabe. Diese ist im Testmodus noch nicht implementiert."))}
  if err:=e.DeferCreateMessage(true);err!=nil{return err}
  go func(){
   err:=n.join(client,*gid,ch,capture)
   msg:="Schlachtecho verbunden."
   if err!=nil{msg="Verbindung fehlgeschlagen.";slog.Warn("network join failed","err",err)}
   _,_=client.Rest.CreateFollowupMessage(client.ApplicationID,e.Token(),discord.MessageCreate{Content:msg,Flags:discord.MessageFlagEphemeral})
  }()
  return nil
 })
 router.SlashCommand("/leave",func(_ discord.SlashCommandInteractionData,e *handler.CommandEvent)error{
  gid:=e.GuildID()
  member:=e.Member()
  if gid==nil||member==nil||!member.Permissions.Has(discord.PermissionManageGuild){return e.CreateMessage(ephemeral("Keine Berechtigung."))}
  if err:=e.DeferCreateMessage(true);err!=nil{return err}
  go func(){
   n.leave(client,*gid,capture)
   _,_=client.Rest.CreateFollowupMessage(client.ApplicationID,e.Token(),discord.MessageCreate{Content:"Bot getrennt.",Flags:discord.MessageFlagEphemeral})
  }()
  return nil
 })
}

func(n *networkMode) join(client *bot.Client,gid,ch snowflake.ID,capture bool)error{
 n.mu.Lock()
 defer n.mu.Unlock()
 if n.ctx==nil||n.ctx.Err()!=nil||!n.allowed(gid,capture)||capture{return fmt.Errorf("endpoint not authorized")}
 key:=manager.NetworkEndpoint{GuildID:gid,Capture:capture}
 _=n.lifecycle.Update(n.ctx,key,0,false,nil)
 ctx,cancel:=context.WithTimeout(n.ctx,25*time.Second)
 defer cancel()
 gv:=pool.NewGuildVoice(client.VoiceManager,ch)
 conn,err:=gv.Join(ctx,gid)
 if err!=nil{return err}
 err=n.lifecycle.Update(n.ctx,key,ch,true,func(ctx context.Context)(func(),error){
  return manager.AttachEcho(ctx,conn,n.network,n.metrics.ForGuild(ctx,gid))
 })
 if err!=nil{gv.Leave(ctx,gid)}
 return err
}

func(n *networkMode) leave(client *bot.Client,gid snowflake.ID,capture bool){
 n.mu.Lock()
 defer n.mu.Unlock()
 if n.ctx==nil{return}
 _=n.lifecycle.Update(n.ctx,manager.NetworkEndpoint{GuildID:gid,Capture:capture},0,false,nil)
 ctx,cancel:=context.WithTimeout(context.Background(),5*time.Second)
 defer cancel()
 pool.NewGuildVoice(client.VoiceManager,0).Leave(ctx,gid)
}

