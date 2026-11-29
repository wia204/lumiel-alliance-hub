package ally

import (
 "sync"

 "github.com/disgoorg/snowflake/v2"
 "github.com/sealbro/go-discord-caller/internal/opus"
)

// Network is a host-independent, in-memory audio distributor. Discord
// authorization and voice lifecycle are intentionally handled by its callers.
// A source and a receiver may coexist on the same guild, but its own audio
// is not routed back to it. Each sender supplies a separately encoded stream.
type Network struct {
 includeLocal bool
 mu sync.RWMutex
 senders map[snowflake.ID]*networkSender
 receivers map[snowflake.ID]*networkReceiver
}

type networkSender struct{ identity byte }
type networkReceiver struct { sink RelaySink }

func NewNetwork() *Network {
 return &Network{
  senders: make(map[snowflake.ID]*networkSender),
  receivers: make(map[snowflake.ID]*networkReceiver),
 }
}

// NewNetworkWithLocalRelay also routes to a receiver on the sender's guild.
 // Callers must enforce distinct authorized voice channels.
func NewNetworkWithLocalRelay() *Network {
 n := NewNetwork()
 n.includeLocal = true
 return n
}

// RegisterSender returns a publish function and an idempotent detach
// function. Replacing a registration invalidates its old publisher.
// Publish takes ownership of the encoded packet even if detached.
func (n *Network) RegisterSender(id snowflake.ID) (publish func([]byte), detach func()) {
 // Use a non-zero-sized registration token (Go may coalesce zero-size pointers).
 token := &networkSender{}
 n.mu.Lock()
 n.senders[id]=token
 n.mu.Unlock()
 return func(pkt []byte) {
  defer opus.PutEncodedFrame(pkt)
  n.mu.RLock()
  defer n.mu.RUnlock()
  if n.senders[id]!=token || len(pkt)==0 { return }
  for target,receiver:=range n.receivers {
   if target!=id || n.includeLocal { receiver.sink(id,opus.CopyOpusFrame(pkt)) }
  }
 },func(){
  n.mu.Lock()
  defer n.mu.Unlock()
  if n.senders[id]==token { delete(n.senders,id) }
 }
}

// RegisterReceiver replaces any prior receiver for the guild. The sink must
// not block or call back into Network; it owns every packet it receives.
// Detach waits for in-flight delivery before returning.
func (n *Network) RegisterReceiver(id snowflake.ID,sink RelaySink) func() {
 if sink==nil { return func(){} }
 token:= &networkReceiver{sink:sink}
 n.mu.Lock()
 n.receivers[id]=token
 n.mu.Unlock()
 return func(){
  n.mu.Lock()
  defer n.mu.Unlock()
  if n.receivers[id]==token { delete(n.receivers,id) }
 }
}

func (n *Network) HasSender(id snowflake.ID) bool {
 n.mu.RLock()
 defer n.mu.RUnlock()
 return n.senders[id]!=nil
}

func (n *Network) Counts()(senders,receivers int) {
 n.mu.RLock()
 defer n.mu.RUnlock()
 return len(n.senders),len(n.receivers)
}
