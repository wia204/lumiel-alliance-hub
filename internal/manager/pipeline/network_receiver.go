package pipeline

import (
 "errors"
 "sync"

 hraban "github.com/hraban/opus"
 "github.com/sealbro/go-discord-caller/internal/ally"
 "github.com/sealbro/go-discord-caller/internal/opus"
 "github.com/sealbro/go-discord-caller/internal/telemetry"
 "github.com/disgoorg/snowflake/v2"
)

// AttachNetworkReceiver connects an authorized, already configured output
// mixer to the host-independent network. The caller owns mixer execution and
// Discord playback. Stop must run before the output mixer is destroyed.
func AttachNetworkReceiver(network *ally.Network, gm telemetry.GuildMetrics, mixer *opus.Mixer) (stop func(), err error) {
 if network==nil||mixer==nil {return nil,errors.New("network and output mixer required")}
 dests:=[]*DestChannel{{ChannelID:ListenDestID}}
 mixers:=map[snowflake.ID]*opus.Mixer{ListenDestID:mixer}
 b:=newRelayBridge(gm,nil,dests,mixers,hraban.NewDecoder)
 if b==nil{return nil,errors.New("cannot initialize network receiver decoder")}
 b.attached=network.HasSender
 done:=make(chan struct{})
 go func(){defer close(done);b.run()}()
 detach:=network.RegisterReceiver(gm.GuildID(),b.receive)
 var once sync.Once
 return func(){once.Do(func(){detach();b.stop();<-done})},nil
}
