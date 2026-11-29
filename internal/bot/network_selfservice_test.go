package bot

import (
 "testing"
 "encoding/json"
 "fmt"
 "github.com/disgoorg/disgo/bot"
 "github.com/disgoorg/disgo/discord"
 "github.com/disgoorg/snowflake/v2"
)

func TestSelfServiceGuildApproval(t *testing.T) {
 got, err := parseSelfServiceGuilds("12, 34,12")
 if err != nil || len(got)!=2 || !got[12] || !got[34] || got[56] { t.Fatalf("approval: %v %v", got, err) }
 for _, raw := range []string{"0","x","12:x"} {
  if _,err:=parseSelfServiceGuilds(raw);err==nil { t.Fatalf("accepted invalid guild %q",raw) }
 }
 empty,err:=parseSelfServiceGuilds("")
 if err!=nil || len(empty)!=0 { t.Fatal("default must not admit unknown guilds") }
}

func TestUniqueNetworkChannel(t *testing.T) {
 for _, ids := range [][]snowflake.ID{nil,{0},{1,2}} {
  if _,ok:=uniqueNetworkChannel(ids);ok { t.Fatalf("accepted ambiguous or empty channel list %v",ids) }
 }
 if id,ok:=uniqueNetworkChannel([]snowflake.ID{42}); !ok || id!=42 { t.Fatal("unique channel not selected") }
 if networkChannelName(true)==networkChannelName(false) { t.Fatal("capture and echo labels must be distinct") }
}

func cachedVoiceRoom(t *testing.T, client *bot.Client, id snowflake.ID, name string) {
 t.Helper()
 var ch discord.GuildVoiceChannel
 raw := fmt.Sprintf(`{"id":"%d","guild_id":"%d","type":2,"name":%q,"position":0,"permission_overwrites":[]}`,id,cacheTestGuild,name)
 if err:=json.Unmarshal([]byte(raw),&ch);err!=nil { t.Fatal(err) }
 client.Caches.AddChannel(ch)
}

func TestSelfServiceDiscoveryAndRolelessAuthorization(t *testing.T) {
 client:=&bot.Client{Caches:newOwnerCaches()}
 client.Caches.AddGuild(discord.CacheGuild{Guild:discord.Guild{ID:cacheTestGuild}})
 // Normal channels are not automatically captured.
 cachedVoiceRoom(t,client,cacheTestChannel,"Private Gesprächsrunde")
 if _,ok:=discoverNetworkBinding(client,cacheTestGuild,true);ok { t.Fatal("private voice channel selected") }
 cachedVoiceRoom(t,client,cacheTestChannel,captureChannelName)
 cachedVoiceRoom(t,client,201,echoChannelName)
 b,ok:=discoverNetworkBinding(client,cacheTestGuild,true)
 if !ok||b.channelID!=cacheTestChannel||!b.selfService||b.roleID!=0 { t.Fatalf("unexpected capture binding %+v %v",b,ok) }
 echo,ok:=discoverNetworkBinding(client,cacheTestGuild,false)
 if !ok||echo.channelID!=201||echo.capture { t.Fatal("echo channel not independently discovered") }
 joinVoice(client.Caches,10)
 joinVoice(client.Caches,11)
 joinVoice(client.Caches,12)
 client.Caches.AddMember(discord.Member{GuildID:cacheTestGuild,User:discord.User{ID:10,Bot:true}})
 client.Caches.AddMember(discord.Member{GuildID:cacheTestGuild,User:discord.User{ID:11}})
 client.Caches.AddMember(discord.Member{GuildID:cacheTestGuild,User:discord.User{ID:12,Bot:true}})
 if !b.allow(client,10,11) { t.Fatal("human in designated live room still needs a role") }
 if b.allow(client,10,12)||b.allow(client,10,10)||b.allow(client,10,99) { t.Fatal("bot or unknown user admitted") }
 legacy:=b
 legacy.selfService=false
 legacy.roleID=555
 if legacy.allow(client,10,11) { t.Fatal("legacy role check bypassed") }
 other:=snowflake.ID(201)
 client.Caches.AddVoiceState(discord.VoiceState{GuildID:cacheTestGuild,UserID:11,ChannelID:&other})
 if b.allow(client,10,11) { t.Fatal("user in echo room captured") }
 joinVoice(client.Caches,11)
 cachedVoiceRoom(t,client,202,captureChannelName)
 if _,ok:=discoverNetworkBinding(client,cacheTestGuild,true);ok { t.Fatal("ambiguous channel selected") }
 client.Caches.RemoveChannel(202)
 cachedVoiceRoom(t,client,cacheTestChannel,"Private Gesprächsrunde")
 if b.allow(client,10,11) { t.Fatal("renamed live room continues capture") }
 if _,ok:=discoverNetworkBinding(client,cacheTestGuild,true);ok { t.Fatal("renamed room still registered") }
 cachedVoiceRoom(t,client,cacheTestChannel,captureChannelName)
 client.Caches.RemoveGuild(cacheTestGuild)
 if b.allow(client,10,11) { t.Fatal("removed guild still authorized") }
}
