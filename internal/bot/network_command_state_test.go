package bot
import("testing";"path/filepath";"github.com/disgoorg/snowflake/v2")
func TestCommandStateConsentAndPersistence(t *testing.T){
 r,err:=openNetworkPartnerRegistry(filepath.Join(t.TempDir(),"partners.json"),map[snowflake.ID]bool{10:true});if err!=nil{t.Fatal(err)}
 path:=filepath.Join(t.TempDir(),"channels.json")
 s,err:=openNetworkCommandState(path,r,nil,nil,nil);if err!=nil{t.Fatal(err)}
 if s.setRoom(99,true,20,1,20,false)==nil{t.Fatal("unknown guild joined")}
 if err=s.setRoom(10,true,20,1,20,false);err!=nil{t.Fatal(err)}
 if s.speaker(10,20,1){t.Fatal("joined without consent")}
 if err=s.start(10,20,1);err!=nil{t.Fatal(err)}
 if err=s.start(10,20,2);err!=nil{t.Fatal(err)}
 if !s.speaker(10,20,1)||!s.speaker(10,20,2){t.Fatal("parallel speakers rejected")}
 if s.stop(10,2,1,false,false)==nil{t.Fatal("unprivileged speaker stopped another")}
 s.removeSpeaker(10,2);if s.speaker(10,20,2){t.Fatal("speaker move retained consent")}
 if err=r.set(10,false);err!=nil{t.Fatal(err)};if err=r.set(10,true);err!=nil{t.Fatal(err)};if s.speaker(10,20,1){t.Fatal("reapproval restored stale consent")}
 if s.setRoom(10,false,20,2,20,false)==nil{t.Fatal("loop allowed")}
 if s.setRoom(10,true,21,3,21,false)==nil{t.Fatal("outsider moved bot")}
 s,err=openNetworkCommandState(path,r,nil,nil,nil);if err!=nil||!s.bound(10,true,20)||s.speaker(10,20,1){t.Fatal("channel persistence or consent reset failed",err)}
 if err=s.setRoom(10,true,0,1,0,false);err!=nil{t.Fatal(err)}
 s,err=openNetworkCommandState(path,r,nil,nil,nil);if err!=nil||s.bound(10,true,20)||!s.overridden(10,true){t.Fatal("leave not persistent",err)}
}
