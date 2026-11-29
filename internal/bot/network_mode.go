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
 "github.com/disgoorg/disgo/events"
 "github.com/disgoorg/disgo/gateway"
 "github.com/sealbro/go-discord-caller/internal/dave"
 "go.opentelemetry.io/otel/metric"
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
 active sync.Map // NetworkEndpoint -> channel ID
 consent sync.Map // [guild,user] -> channel ID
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
  discord.SlashCommandCreate{Name:"speak",Description:"Eigene Stimme für die Live-Übertragung freigeben",Contexts:guildOnly},
  discord.SlashCommandCreate{Name:"mute",Description:"Eigene Sprachfreigabe widerrufen",Contexts:guildOnly},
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
  if err:=e.DeferCreateMessage(true);err!=nil{return err}
  go func(){
   err:=n.join(client,*gid,ch,capture)
   msg:="Schlachtecho verbunden."
   if capture{msg="Schlachtruf verbunden. Sprecher müssen /speak zur Live-Übertragung an freigegebene Allianzserver bestätigen."}
   if err!=nil{msg="Verbindung fehlgeschlagen.";slog.Warn("network join failed","err",err)}
   _,_=e.CreateFollowupMessage(ephemeral(msg))
  }()
  return nil
 })
 if capture {
  router.SlashCommand("/speak",func(_ discord.SlashCommandInteractionData,e *handler.CommandEvent)error{
   gid,m:=e.GuildID(),e.Member()
   if gid==nil||m==nil||m.Member.User.Bot||!n.allowed(*gid,true){return e.CreateMessage(ephemeral("Nicht freigegeben."))}
   id:=m.Member.User.ID
   ch,ok:=n.active.Load(manager.NetworkEndpoint{GuildID:*gid,Capture:true})
   vs,present:=client.Caches.VoiceState(*gid,id)
   if !ok||!present||vs.ChannelID==nil||*vs.ChannelID!=ch.(snowflake.ID){return e.CreateMessage(ephemeral("Bitte den aktiven Schlachtruf-Kanal betreten."))}
   n.consent.Store([2]snowflake.ID{*gid,id},ch)
   return e.CreateMessage(ephemeral("Deine Stimme wird live an freigegebene Allianzserver übertragen. /mute beendet deine Freigabe."))
  })
  router.SlashCommand("/mute",func(_ discord.SlashCommandInteractionData,e *handler.CommandEvent)error{
   if gid,m:=e.GuildID(),e.Member();gid!=nil&&m!=nil{n.consent.Delete([2]snowflake.ID{*gid,m.Member.User.ID})}
   return e.CreateMessage(ephemeral("Sprachfreigabe beendet."))
  })
 }
 router.SlashCommand("/leave",func(_ discord.SlashCommandInteractionData,e *handler.CommandEvent)error{
  gid:=e.GuildID()
  member:=e.Member()
  if gid==nil||member==nil||!member.Permissions.Has(discord.PermissionManageGuild){return e.CreateMessage(ephemeral("Keine Berechtigung."))}
  if err:=e.DeferCreateMessage(true);err!=nil{return err}
  go func(){
   n.leave(client,*gid,capture)
   _,_=e.CreateFollowupMessage(ephemeral("Bot getrennt."))
  }()
  return nil
 })
}

func(n *networkMode) join(client *bot.Client,gid,ch snowflake.ID,capture bool)error{
 n.mu.Lock()
 defer n.mu.Unlock()
 if n.ctx==nil||n.ctx.Err()!=nil||!n.allowed(gid,capture){return fmt.Errorf("endpoint not authorized")}
 key:=manager.NetworkEndpoint{GuildID:gid,Capture:capture}
 n.active.Delete(key)
 if capture{n.clearConsent(gid)}
 _=n.lifecycle.Update(n.ctx,key,0,false,nil)
 ctx,cancel:=context.WithTimeout(n.ctx,25*time.Second)
 defer cancel()
 gv:=pool.NewGuildVoice(client.VoiceManager,ch)
 conn,err:=gv.Join(ctx,gid)
 if err!=nil{return err}
 err=n.lifecycle.Update(n.ctx,key,ch,true,func(ctx context.Context)(func(),error){
  if capture {
   return manager.AttachCall(ctx,conn,n.network,n.metrics.ForGuild(ctx,gid),client.ApplicationID,func(id snowflake.ID)bool{
    approved,ok:=n.consent.Load([2]snowflake.ID{gid,id})
    if !ok||approved!=ch{return false}
    m,ok:=client.Caches.Member(gid,id)
    if !ok||m.User.Bot{return false}
    vs,ok:=client.Caches.VoiceState(gid,id)
    self,connected:=client.Caches.VoiceState(gid,client.ApplicationID)
    return ok&&vs.ChannelID!=nil&&*vs.ChannelID==ch&&connected&&self.ChannelID!=nil&&*self.ChannelID==ch
   })
  }
  return manager.AttachEcho(ctx,conn,n.network,n.metrics.ForGuild(ctx,gid))
 })
 if err!=nil{gv.Leave(ctx,gid)}else{n.active.Store(key,ch)}
 return err
}

func(n *networkMode) leave(client *bot.Client,gid snowflake.ID,capture bool){
 n.mu.Lock()
 defer n.mu.Unlock()
 if n.ctx==nil{return}
 key:=manager.NetworkEndpoint{GuildID:gid,Capture:capture}
 n.active.Delete(key)
 if capture{n.clearConsent(gid)}
 _=n.lifecycle.Update(n.ctx,key,0,false,nil)
 ctx,cancel:=context.WithTimeout(context.Background(),5*time.Second)
 defer cancel()
 pool.NewGuildVoice(client.VoiceManager,0).Leave(ctx,gid)
}


func(n *networkMode) clearConsent(gid snowflake.ID){
 n.consent.Range(func(k,v any)bool{if k.([2]snowflake.ID)[0]==gid{n.consent.Delete(k)};return true})
}

// RunNetwork starts the two independent Discord applications in one process.
// No legacy commands, relay codes or legacy session manager are started.
func RunNetwork(ctx context.Context,callToken,echoToken string,meter metric.Meter)error{
 if callToken==""||echoToken==""||callToken==echoToken{return fmt.Errorf("two distinct bot tokens required")}
 metrics,err:=telemetry.NewMetrics(meter)
 if err!=nil{return err}
 n,err:=newNetworkMode(metrics)
 if err!=nil{return err}
 n.ctx=ctx
 clients:=make([]*bot.Client,0,2)
 defer func(){
  n.mu.Lock()
  n.lifecycle.Close()
  n.mu.Unlock()
  for _,c:=range clients{closeCtx,cancel:=context.WithTimeout(context.Background(),5*time.Second);c.Close(closeCtx);cancel()}
 }()
 for _,spec:=range []struct{token string;capture bool}{{callToken,true},{echoToken,false}}{
  r:=handler.New()
  stats:=dave.NewStats()
  stalls:=dave.NewEncryptStalls()
  c,err:=NewOwnerClient(spec.token,stats,stalls,bot.WithGatewayConfigOpts(gateway.WithIntents(gateway.IntentGuilds,gateway.IntentGuildMembers,gateway.IntentGuildVoiceStates)),bot.WithEventListeners(r))
  if err!=nil{return err}
  clients=append(clients,c)
  capture:=spec.capture
  n.register(c,r,capture)
  changed:=func(gid,uid snowflake.ID){
   if uid!=c.ApplicationID{if capture{n.consent.Delete([2]snowflake.ID{gid,uid})};return}
   go func(){
    n.mu.Lock()
    defer n.mu.Unlock()
    key:=manager.NetworkEndpoint{GuildID:gid,Capture:capture}
    ch,ok:=n.active.Load(key)
    if !ok{return}
    vs,ok:=c.Caches.VoiceState(gid,uid)
    if ok&&vs.ChannelID!=nil&&*vs.ChannelID==ch.(snowflake.ID){return}
    n.active.Delete(key)
    if capture{n.clearConsent(gid)}
    _=n.lifecycle.Update(ctx,key,0,false,nil)
    leaveCtx,cancel:=context.WithTimeout(context.Background(),5*time.Second)
    defer cancel()
    pool.NewGuildVoice(c.VoiceManager,0).Leave(leaveCtx,gid)
   }()
  }
  c.AddEventListeners(bot.NewListenerFunc(func(e *events.GuildVoiceLeave){changed(e.VoiceState.GuildID,e.Member.User.ID)}),bot.NewListenerFunc(func(e *events.GuildVoiceMove){changed(e.VoiceState.GuildID,e.Member.User.ID)}))
  if err:=c.OpenGateway(ctx);err!=nil{return err}
  commands:=networkCommands()
  if !capture{commands=[]discord.ApplicationCommandCreate{commands[0],commands[3]}}
  if _,err:=c.Rest.SetGlobalCommands(c.ApplicationID,commands);err!=nil{return err}
 }
 <-ctx.Done()
 return nil
}
