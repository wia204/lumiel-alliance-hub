package manager

import (
 "context"
 "errors"
 "sync"
 "time"

 "github.com/disgoorg/disgo/voice"
 "github.com/disgoorg/snowflake/v2"
 hraban "github.com/hraban/opus"
 "github.com/sealbro/go-discord-caller/internal/ally"
 "github.com/sealbro/go-discord-caller/internal/opus"
 "github.com/sealbro/go-discord-caller/internal/telemetry"
)

// Recheck individual consent at the mixer input, including queued frames.
type authorizedCallSource struct{*opus.SourceBuffer;allow func()bool}
func(s *authorizedCallSource)Pull()(opus.Frame,bool){if !s.allow(){s.Drain();return opus.Frame{},false};return s.SourceBuffer.Pull()}

type callInput struct {
 decoder *hraban.Decoder
 buffer *opus.SourceBuffer
}

type callReceiver struct {
 voice.OpusFrameReceiver
 mu sync.Mutex
 closed bool
 botID snowflake.ID
 allow func(snowflake.ID) bool
 mixer *opus.Mixer
 inputs map[snowflake.ID]callInput
}

func (r *callReceiver) ReceiveOpusFrame(id snowflake.ID,p *voice.Packet) error {
 if p==nil||len(p.Opus)==0||id==0||id==r.botID{return nil}
 r.mu.Lock()
 defer r.mu.Unlock()
 if r.closed{return nil}
 if !r.allow(id){r.remove(id);return nil}
 input,ok:=r.inputs[id]
 if !ok {
  if len(r.inputs)>=128{return nil}
  dec,err:=hraban.NewDecoder(opus.MixerSampleRate,opus.MixerChannels)
  if err!=nil{return err}
  input=callInput{decoder:dec,buffer:opus.NewSourceBuffer(func(){})}
  r.inputs[id]=input
  r.mixer.AddInput(id, &authorizedCallSource{SourceBuffer:input.buffer,allow:func()bool{return r.allow(id)}})
 }
 pcm:=opus.GetPCM()
 n,err:=input.decoder.Decode(p.Opus,pcm)
 if err!=nil||n<=0||n*opus.MixerChannels>len(pcm){opus.PutPCM(pcm);return nil}
 input.buffer.Feed(opus.Frame{PCM:pcm[:n*opus.MixerChannels],Opus:opus.CopyOpusFrame(p.Opus),CreatedAt:time.Now()})
 return nil
}

func (r *callReceiver) remove(id snowflake.ID){
 if input,ok:=r.inputs[id];ok{
  r.mixer.RemoveInput(id)
  input.buffer.Drain()
  delete(r.inputs,id)
 }
}

func (r *callReceiver) CleanupUser(id snowflake.ID){
 r.mu.Lock()
 defer r.mu.Unlock()
 r.remove(id)
}

func (r *callReceiver) Close(){
 r.mu.Lock()
 defer r.mu.Unlock()
 r.closed=true
 for id:=range r.inputs{r.remove(id)}
}

// AttachCall configures a capture-only Schlachtruf connection. The caller
// must verify guild/channel authorization and supply a live, fail-closed
// permission filter that rejects ALL bot accounts and unknown users.
// Each human voice has its own decoder and input before guild-level mixing.
// The returned stop function must be called on channel move or disconnect.
func AttachCall(ctx context.Context,conn voice.Conn,network *ally.Network,gm telemetry.GuildMetrics,botID snowflake.ID,allow func(snowflake.ID)bool)(func(),error){
 return AttachCallAuthorized(ctx,conn,network,gm,botID,allow,func()bool{return true})
}

// In addition to per-user packet admission, recheck the channel and partner
// authorization at the mixed-audio egress. This drops already buffered audio
// when a live room is renamed, the bot moves, or the partner is revoked.
func guardedNetworkCallSink(publish func([]byte),authorized func()bool)func([]byte){
 return func(pkt []byte){
  if !authorized(){opus.PutEncodedFrame(pkt);return}
  publish(pkt)
 }
}
func AttachCallAuthorized(ctx context.Context,conn voice.Conn,network *ally.Network,gm telemetry.GuildMetrics,botID snowflake.ID,allow func(snowflake.ID)bool,authorized func()bool)(func(),error){
 if conn==nil||network==nil||allow==nil||authorized==nil||botID==0{return nil,errors.New("call requires connection, network and explicit capture authorization")}
 if err:=ctx.Err();err!=nil{return nil,err}
 mx,err:=opus.NewMixer(gm.Opus)
 if err!=nil{return nil,err}
 publish,detach:=network.RegisterSender(gm.GuildID())
 mx.SetSink(guardedNetworkCallSink(publish,authorized))
 receiver:= &callReceiver{botID:botID,allow:allow,mixer:mx,inputs:make(map[snowflake.ID]callInput)}
 provider:=opus.NewEmptyVoiceProvider()
 conn.SetOpusFrameProvider(provider)
 conn.SetOpusFrameReceiver(receiver)
 runCtx,cancel:=context.WithCancel(ctx)
 done:=make(chan struct{})
 go func(){defer close(done);mx.Run(runCtx)}()
 var once sync.Once
 stop:=func(){once.Do(func(){
  detach()
  receiver.Close()
  cancel()
  <-done
  provider.Close()
 })}
 go func(){<-runCtx.Done();stop()}()
 return stop,nil
}
