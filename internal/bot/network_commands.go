package bot

import (
 "fmt"
 "strings"
 "github.com/disgoorg/disgo/bot"
 "github.com/disgoorg/disgo/discord"
 "github.com/disgoorg/disgo/handler"
 "github.com/disgoorg/snowflake/v2"
)
func buildNetworkCommands(capture bool)[]discord.ApplicationCommandCreate{
 contexts:=[]discord.InteractionContextType{discord.InteractionContextTypeGuild}
 list:=[]discord.ApplicationCommandCreate{
  discord.SlashCommandCreate{Name:"join",Description:"Bot in deinen aktuellen Sprachkanal rufen",Contexts:contexts},
  discord.SlashCommandCreate{Name:"leave",Description:"Bot vom Sprachkanal trennen",Contexts:contexts},
  discord.SlashCommandCreate{Name:"status",Description:"Aktuellen Schlachtnetz-Status anzeigen",Contexts:contexts},
 }
 if capture{
  opts:=[]discord.ApplicationCommandOption{}
  for i:=1;i<=5;i++{opts=append(opts,discord.ApplicationCommandOptionUser{Name:fmt.Sprintf("user%d",i),Description:"Sprecher zur eigenen Live-Freigabe einladen"})}
  list=append(list,discord.SlashCommandCreate{Name:"start",Description:"Eigene Stimme live freigeben oder Sprecher einladen",Contexts:contexts,Options:opts},discord.SlashCommandCreate{Name:"stop",Description:"Live-Freigabe beenden",Contexts:contexts,Options:[]discord.ApplicationCommandOption{discord.ApplicationCommandOptionUser{Name:"user",Description:"Einzelnen Sprecher stoppen"},discord.ApplicationCommandOptionBool{Name:"all",Description:"Alle Sprecher stoppen"}}})
 }
 return list
}
func registerNetworkCommands(router handler.Router,c *bot.Client,botID snowflake.ID,capture bool,s *networkCommandState){
 run:=func(d discord.SlashCommandInteractionData,e *handler.CommandEvent)error{
  reply:=func(msg string)error{return e.CreateMessage(ephemeral(msg))}
  guild,member:=e.GuildID(),e.Member()
  if guild==nil||member==nil||member.Member.User.Bot{return reply("Nur auf einem Discord-Server nutzbar.")}
  g,u:=*guild,member.Member.User.ID
  if !s.admitted(g){return reply("Dieser Server ist noch nicht für das Schlachtnetz freigegeben.")}
  admin:=member.Permissions.Has(discord.PermissionAdministrator)||member.Permissions.Has(discord.PermissionManageGuild)
  ch:=snowflake.ID(0);if v,ok:=c.Caches.VoiceState(g,u);ok&&v.ChannelID!=nil{ch=*v.ChannelID}
  switch d.CommandName(){
  case "join":
   channel,ok:=c.Caches.Channel(ch);if !ok||channel.GuildID()!=g||channel.Type()!=discord.ChannelTypeGuildVoice{return reply("Betritt zuerst einen Sprachkanal.")}
   bm,ok:=c.Caches.Member(g,botID);if !ok{return reply("Bot-Berechtigungen noch nicht verfügbar.")}
   required:=discord.PermissionViewChannel|discord.PermissionConnect;if !capture{required|=discord.PermissionSpeak}
   if !c.Caches.MemberPermissionsInChannel(channel,bm).Has(required){return reply("Dem Bot fehlen die nötigen Sprachkanal-Berechtigungen.")}
   if err:=s.setRoom(g,capture,ch,u,ch,admin);err!=nil{return reply(err.Error())}
   if capture{return reply("Schlachtruf verbindet sich. Noch keine neue Sprecherfreigabe. /start überträgt deine Stimme live an alle Empfängerserver.")}
   return reply("Schlachtecho verbindet sich. Die Wiedergabe startet automatisch.")
  case "leave":
   if err:=s.setRoom(g,capture,0,u,ch,admin);err!=nil{return reply(err.Error())};return reply("Verbindung wird getrennt.")
  case "status":
   r:=s.room(g,capture);if r.Channel==0{return reply("Kein Sprachkanal gewählt. /join verbindet den Bot.")}
   v,ok:=c.Caches.VoiceState(g,botID);status:="Verbindung ausstehend";if ok&&v.ChannelID!=nil&&*v.ChannelID==r.Channel{status="Verbunden"}
   msg:=status+" · <#"+r.Channel.String()+">"
   if capture&&!s.overridden(g,true){return reply(msg+" · bisherige Rollenbindung. /join im Kanal stellt auf persönliche Sprecherfreigabe um.")}
    if capture{msg+=fmt.Sprintf("\nFreigegebene Sprecher: %d",len(s.activeSpeakers(g)));for _,id:=range s.activeSpeakers(g){msg+="\n<@"+id.String()+">"}}
   return reply(msg)
  case "start":
   if !capture{return reply("Schlachtecho empfängt ausschließlich.")}
   if ch==0||!s.overridden(g,true)||s.room(g,true).Channel!=ch{return reply("Nutze /join im gewünschten Sprachkanal.")}
   self:=true;targets:=[]string{};targetIDs:=[]snowflake.ID{};seen:=map[snowflake.ID]bool{}
   for i:=1;i<=5;i++{if x,ok:=d.OptUser(fmt.Sprintf("user%d",i));ok{if len(seen)==0{self=false};if seen[x.ID]{continue};seen[x.ID]=true;if x.ID==u{self=true;continue};if x.Bot{continue};v,ok:=c.Caches.VoiceState(g,x.ID);if ok&&v.ChannelID!=nil&&*v.ChannelID==ch{targets=append(targets,"<@"+x.ID.String()+">");targetIDs=append(targetIDs,x.ID)}}}
   msg:=""
   if self{if err:=s.start(g,ch,u);err!=nil{return reply(err.Error())};msg="Deine Stimme wird live an die Allianz übertragen. /stop beendet deine Freigabe. "}
   if len(targets)>0{msg+="Schlachtruf ruft "+strings.Join(targets,", ")+". Bestätigt eure eigene Live-Übertragung an die Allianz mit /start. /stop beendet sie.";return e.CreateMessage(discord.MessageCreate{Content:msg,AllowedMentions:&discord.AllowedMentions{Users:targetIDs}})}
   if msg==""{msg="Keine gültigen Sprecher im gewählten Sprachkanal."}
   return reply(msg)
  case "stop":
   if !capture{return reply("Schlachtecho empfängt ausschließlich.")}
   if !s.overridden(g,true){return reply("Bisherige Rollenbindung aktiv. /join stellt auf persönliche Freigabe um; /leave trennt den Bot.")}
    target:=u;if x,ok:=d.OptUser("user");ok{target=x.ID};all,_:=d.OptBool("all")
   if err:=s.stop(g,u,target,all,admin);err!=nil{return reply(err.Error())};return reply("Sprecherfreigabe beendet.")
  }
  return reply("Unbekannter Befehl.")
 }
 for _,name:=range []string{"join","leave","status"}{router.SlashCommand("/"+name,run)}
 if capture{router.SlashCommand("/start",run);router.SlashCommand("/stop",run)}
}
