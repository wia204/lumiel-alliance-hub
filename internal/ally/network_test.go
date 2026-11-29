package ally

import (
 "testing"

 "github.com/disgoorg/snowflake/v2"
 "github.com/sealbro/go-discord-caller/internal/opus"
)

func TestNetworkIndependentParticipants(t *testing.T) {
 n:=NewNetwork()
 a,stopA:=n.RegisterSender(1)
 b,stopB:=n.RegisterSender(2)
 defer stopB()
 got:=map[snowflake.ID][]byte{}
 stopR:=n.RegisterReceiver(3,func(src snowflake.ID,p []byte){
  defer opus.PutEncodedFrame(p)
  got[src]=append(got[src],p...)
 })
 defer stopR()
 stopLocal:=n.RegisterReceiver(1,func(src snowflake.ID,p []byte){
  defer opus.PutEncodedFrame(p)
  if src==1 {t.Error("sender audio returned to its own guild")}
 })
 defer stopLocal()
 a(opus.CopyOpusFrame([]byte{1}))
 b(opus.CopyOpusFrame([]byte{2}))
 if len(got[1])!=1||len(got[2])!=1 {t.Fatal("receiver must receive both independent streams")}
 stopA()
 a(opus.CopyOpusFrame([]byte{3}))
 b(opus.CopyOpusFrame([]byte{4}))
 if len(got[1])!=1||len(got[2])!=2 {t.Fatal("stopping one source must not stop another")}
 stopR()
 b(opus.CopyOpusFrame([]byte{5}))
 if len(got[2])!=2 {t.Fatal("detached receiver got audio")}
 if s,r:=n.Counts();s!=1||r!=1 {t.Fatalf("counts: %d %d",s,r)}
}

func TestNetworkReplacedRegistrations(t *testing.T) {
 n:=NewNetwork()
 old,stopOld:=n.RegisterSender(1)
 fresh,stopFresh:=n.RegisterSender(1)
 defer stopFresh()
 calls:=0
 stopOldReceiver:=n.RegisterReceiver(2,func(_ snowflake.ID,p []byte){
  opus.PutEncodedFrame(p)
  t.Error("replaced receiver got audio")
 })
 stopNewReceiver:=n.RegisterReceiver(2,func(_ snowflake.ID,p []byte){
  opus.PutEncodedFrame(p)
  calls++
 })
 defer stopNewReceiver()
 stopOld()
 stopOldReceiver()
 old(opus.CopyOpusFrame([]byte{1}))
 fresh(opus.CopyOpusFrame([]byte{2}))
 if calls!=1 {t.Fatalf("expected one delivery, got %d",calls)}
}

func TestNetworkLocalRelayOptIn(t *testing.T) {
 n:=NewNetworkWithLocalRelay()
 a,stopA:=n.RegisterSender(1)
 defer stopA()
 b,stopB:=n.RegisterSender(2)
 defer stopB()
 got:=map[snowflake.ID]int{}
 stop:=n.RegisterReceiver(1,func(src snowflake.ID,p []byte){
  defer opus.PutEncodedFrame(p)
  got[src]++
 })
 defer stop()
 a(opus.CopyOpusFrame([]byte{1}))
 b(opus.CopyOpusFrame([]byte{2}))
 if got[1]!=1||got[2]!=1 {t.Fatalf("expected both local and remote voice streams: %v",got)}
}
