package manager

import (
 "testing"
 "github.com/sealbro/go-discord-caller/internal/opus"
)

func TestGuardedNetworkCallSinkDropsBufferedAudioAfterRevocation(t *testing.T){
 authorized:=true
 frames:=0
 sink:=guardedNetworkCallSink(func(p []byte){frames++;opus.PutEncodedFrame(p)},func()bool{return authorized})
 sink(opus.CopyOpusFrame([]byte{1}))
 authorized=false
 sink(opus.CopyOpusFrame([]byte{2}))
 if frames!=1 {t.Fatalf("expected only the pre-revocation frame, got %d",frames)}
}
