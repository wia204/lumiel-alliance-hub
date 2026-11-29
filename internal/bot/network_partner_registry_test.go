package bot

import (
 "context"
 "net/http"
 "net/http/httptest"
 "os"
 "path/filepath"
 "strings"
 "testing"

 "github.com/disgoorg/snowflake/v2"
)

func TestNetworkPartnerRegistryPersistentOverride(t *testing.T) {
 path:=filepath.Join(t.TempDir(),"partners.json")
 id:=snowflake.ID(123456789012345678)
 defaults:=map[snowflake.ID]bool{id:true}
 r,err:=openNetworkPartnerRegistry(path,defaults)
 if err!=nil{t.Fatal(err)}
 if !r.allows(id,true)||r.allows(id,false)||r.allows(77,true)||!r.allows(77,false){t.Fatal("incorrect default decisions")}
 if err:=r.set(id,false);err!=nil{t.Fatal(err)}
 if r.allows(id,true)||r.allows(id,false){t.Fatal("revocation not effective")}
 r,err=openNetworkPartnerRegistry(path,defaults)
 if err!=nil||r.allows(id,true)||r.allows(id,false){t.Fatal("revocation not durable",err)}
 if err:=r.set(id,true);err!=nil{t.Fatal(err)}
 r,err=openNetworkPartnerRegistry(path,defaults)
 if err!=nil||!r.allows(id,true)||r.allows(id,false){t.Fatal("approval not durable",err)}
 if err:=os.WriteFile(path,[]byte("not json"),0600);err!=nil{t.Fatal(err)}
 if _,err:=openNetworkPartnerRegistry(path,defaults);err==nil{t.Fatal("corrupt registry accepted")}
}

func TestNetworkPartnerControlRequiresSecret(t *testing.T){
 r,err:=openNetworkPartnerRegistry(filepath.Join(t.TempDir(),"partners.json"),nil)
 if err!=nil{t.Fatal(err)}
 const secret="test-key-32-characters-minimum-long"
 c:=networkPartnerController{ctx:context.Background(),secret:secret,registry:r}
 const id="123456789012345678"
 request:=func(body,key string)int{
  req:=httptest.NewRequest(http.MethodPost,"/voice-connect/v1/partners",strings.NewReader(body))
  if key!=""{req.Header.Set("Authorization","Bearer "+key)}
  rec:=httptest.NewRecorder()
  c.serve(rec,req)
  return rec.Code
 }
 if got:=request(`{"action":"approve","guildId":"`+id+`"}`,"");got!=403{t.Fatalf("unauthorized approval %d",got)}
 if r.allows(123456789012345678,true){t.Fatal("unauthorized approval written")}
 if got:=request(`{"action":"approve","guildId":"123"}`,secret);got!=400{t.Fatalf("invalid guild accepted %d",got)}
 if got:=request(`{"action":"approve","guildId":"`+id+`"}{}`,secret);got!=400{t.Fatalf("trailing JSON accepted %d",got)}
 if got:=request(`{"action":"approve","guildId":"`+id+`"}`,secret);got!=200||!r.allows(123456789012345678,true){t.Fatalf("valid approval %d",got)}
 if got:=request(`{"action":"revoke","guildId":"`+id+`"}`,secret);got!=200||r.allows(123456789012345678,true)||r.allows(123456789012345678,false){t.Fatalf("valid revocation %d",got)}
 if got:=request(`{"action":"list"}`,secret);got!=200{t.Fatalf("list %d",got)}
}
