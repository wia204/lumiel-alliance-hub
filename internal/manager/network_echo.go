package manager

import (
 "context"
 "errors"
 "sync"

 "github.com/disgoorg/disgo/voice"
 "github.com/sealbro/go-discord-caller/internal/ally"
 "github.com/sealbro/go-discord-caller/internal/manager/pipeline"
 "github.com/sealbro/go-discord-caller/internal/opus"
 "github.com/sealbro/go-discord-caller/internal/telemetry"
)

// AttachEcho installs playback on an already connected, authorized
// Schlachtecho voice connection. The caller must stop this attachment before
// moving, reconnecting or closing the connection. No microphone is installed.
func AttachEcho(ctx context.Context, conn voice.Conn, network *ally.Network, gm telemetry.GuildMetrics) (func(),error) {
 if conn==nil||network==nil{return nil,errors.New("echo requires voice connection and network")}
 mx,err:=opus.NewMixer(gm.Opus)
 if err!=nil{return nil,err}
 out:=make(chan []byte,opus.AudioChanBuf)
 mx.SetSink(func(pkt []byte){
  select{case out<-pkt:default:opus.PutEncodedFrame(pkt)}
 })
 detach,err:=pipeline.AttachNetworkReceiver(network,gm,mx)
 if err!=nil{return nil,err}
 provider:=opus.NewVoiceProvider(out,gm.Provider())
 receiver:=opus.NewEmptyVoiceReceiver()
 conn.SetOpusFrameProvider(provider)
 conn.SetOpusFrameReceiver(receiver)
 runCtx,cancel:=context.WithCancel(ctx)
 done:=make(chan struct{})
 go func(){defer close(done);mx.Run(runCtx)}()
 var once sync.Once
 stop:=func(){once.Do(func(){
  detach()
  cancel()
  <-done
  provider.Close()
  receiver.Close()
  for {select{case pkt:=<-out:opus.PutEncodedFrame(pkt);default:return}}
 })}
 go func(){<-runCtx.Done();stop()}()
 return stop,nil
}
