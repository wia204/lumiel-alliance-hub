package bot

import "testing"

func TestNetworkBindingConfig(t *testing.T) {
 calls,err:=parseNetworkBindings("1:11:111,2:22:222",true)
 if err!=nil||len(calls)!=2||calls[0].guildID!=1||calls[0].channelID!=11||calls[0].roleID!=111||!calls[0].capture {t.Fatalf("capture binding: %+v %v",calls,err)}
 echoes,err:=parseNetworkBindings("1:12,3:33",false)
 if err!=nil||len(echoes)!=2||echoes[0].capture||echoes[0].roleID!=0 {t.Fatalf("echo binding: %+v %v",echoes,err)}
 if err:=validateNetworkBindings(calls,echoes);err!=nil {t.Fatal(err)}
 for _,raw:=range []string{"1:2","1:2:1","1:0:3","x:2:3","1:2:3,1:4:5"} {
  if _,err:=parseNetworkBindings(raw,true);err==nil{t.Errorf("accepted invalid capture config %q",raw)}
 }
 for _,raw:=range []string{"1","1:0","1:2:3","1:2,1:3"} {
  if _,err:=parseNetworkBindings(raw,false);err==nil{t.Errorf("accepted invalid echo config %q",raw)}
 }
 conflict,_:=parseNetworkBindings("1:11",false)
 if validateNetworkBindings(calls,conflict)==nil {t.Fatal("accepted shared capture/playback channel")}
 if validateNetworkBindings(nil,echoes)==nil {t.Fatal("accepted empty capture bindings")}
}
