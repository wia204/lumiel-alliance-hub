package manager

import (
 "context"
 "errors"
 "io"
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
 return AttachEchoAuthorized(ctx,conn,network,gm,func()bool{return true})
}

// guardedEchoProvider checks the current channel immediately before sending.
type guardedEchoProvider struct {
 *opus.VoiceProvider
 allow func()bool
}
func(p *guardedEchoProvider) ProvideOpusFrame()([]byte,error){
 if !p.allow(){p.DiscardFrame();return nil,io.EOF}
 frame,err:=p.VoiceProvider.ProvideOpusFrame()
 if !p.allow(){return nil,io.EOF}
 return frame,err
}

func AttachEchoAuthorized(ctx context.Context,conn voice.Conn,network *ally.Network,gm telemetry.GuildMetrics,allow func()bool)(func(),error){
 if conn==nil||network==nil||allow==nil{return nil,errors.New("echo requires voice connection, network and authorization")}
 if err:=ctx.Err();err!=nil{return nil,err}
 mx,err:=opus.NewMixer(gm.Opus)
 if err!=nil{return nil,err}
 out:=make(chan []byte,opus.AudioChanBuf)
 mx.SetSink(func(pkt []byte){
  if !allow(){opus.PutEncodedFrame(pkt);return}
  select{case out<-pkt:default:opus.PutEncodedFrame(pkt)}
 })
 detach,err:=pipeline.AttachNetworkReceiver(network,gm,mx)
 if err!=nil{return nil,err}
 provider:=opus.NewVoiceProvider(out,gm.Provider())
 receiver:=opus.NewEmptyVoiceReceiver()
 conn.SetOpusFrameProvider(&guardedEchoProvider{VoiceProvider:provider,allow:allow})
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
