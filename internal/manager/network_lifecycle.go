package manager

import (
 "context"
 "errors"
 "sync"

 "github.com/disgoorg/snowflake/v2"
)

// NetworkEndpoint identifies a bot function independently of other guilds
// and of the other bot on its own guild.
type NetworkEndpoint struct {
 GuildID snowflake.ID
 Capture bool
}

type networkAttachment struct {
 channel snowflake.ID
 stop func()
}

// NetworkLifecycle serializes endpoint changes. Attach is called only after
// the caller has verified the Discord connection and channel authorization.
// A failed replacement leaves that endpoint inactive, never on an old channel.
type NetworkLifecycle struct {
 mu sync.Mutex
 endpoints map[NetworkEndpoint]networkAttachment
 closed bool
}

func NewNetworkLifecycle()*NetworkLifecycle{
 return &NetworkLifecycle{endpoints:make(map[NetworkEndpoint]networkAttachment)}
}

// Update detaches on channel zero, starts on a new channel, and ignores
// duplicate channel events. force is used when a connection is replaced.
func (l *NetworkLifecycle) Update(ctx context.Context,key NetworkEndpoint,channel snowflake.ID,force bool,attach func(context.Context)(func(),error))error{
 l.mu.Lock()
 defer l.mu.Unlock()
 if l.closed{return errors.New("network lifecycle closed")}
 if key.GuildID==0{return errors.New("invalid guild")}
 old,exists:=l.endpoints[key]
 if exists&&old.channel==channel&&!force{return nil}
 if exists{delete(l.endpoints,key);old.stop()}
 if channel==0{return nil}
 if err:=ctx.Err();err!=nil{return err}
 if attach==nil{return errors.New("missing authorized attachment")}
 stop,err:=attach(ctx)
 if err!=nil{if stop!=nil{stop()};return err}
 if stop==nil{return errors.New("missing attachment cleanup")}
 if err:=ctx.Err();err!=nil{stop();return err}
 l.endpoints[key]=networkAttachment{channel:channel,stop:stop}
 return nil
}

func(l *NetworkLifecycle) Close(){
 l.mu.Lock()
 defer l.mu.Unlock()
 l.closed=true
 for key,ep:=range l.endpoints{delete(l.endpoints,key);ep.stop()}
}
