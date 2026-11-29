package bot

import (
 "testing"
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
