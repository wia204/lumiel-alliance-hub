package bot

import (
 "encoding/json"
 "errors"
 "fmt"
 "os"
 "sync"

 "github.com/disgoorg/snowflake/v2"
)

type networkCommandKey struct { guild snowflake.ID; capture bool }
type networkCommandRoom struct { Channel snowflake.ID `json:"channel"`; Owner snowflake.ID `json:"owner"` }
type networkCommandDisk struct { Guild snowflake.ID `json:"guild"`; Capture bool `json:"capture"`; networkCommandRoom }
type networkCommandState struct {
 mu sync.RWMutex
 path string
 registry *networkPartnerRegistry
 legacy map[snowflake.ID]bool
 defaults map[networkCommandKey]networkCommandRoom
 rooms map[networkCommandKey]networkCommandRoom
 speakers map[snowflake.ID]map[snowflake.ID]bool
 speakerEpoch map[snowflake.ID]uint64
}

func openNetworkCommandState(path string,r *networkPartnerRegistry,legacy map[snowflake.ID]bool,calls,echoes []networkBinding)(*networkCommandState,error){
 s:=&networkCommandState{path:path,registry:r,legacy:legacy,defaults:map[networkCommandKey]networkCommandRoom{},rooms:map[networkCommandKey]networkCommandRoom{},speakers:map[snowflake.ID]map[snowflake.ID]bool{},speakerEpoch:map[snowflake.ID]uint64{}}
 for _,bindings:=range [][]networkBinding{calls,echoes}{for _,b:=range bindings{s.defaults[networkCommandKey{b.guildID,b.capture}]=networkCommandRoom{Channel:b.channelID}}}
 raw,err:=os.ReadFile(path)
 if errors.Is(err,os.ErrNotExist){return s,nil};if err!=nil{return nil,err}
 var rows []networkCommandDisk
 if len(raw)>100000||json.Unmarshal(raw,&rows)!=nil||len(rows)>1000{return nil,fmt.Errorf("invalid channel registry")}
 for _,row:=range rows {k:=networkCommandKey{row.Guild,row.Capture};if row.Guild==0||(row.Channel!=0&&row.Owner==0){return nil,fmt.Errorf("invalid saved channel")};if _,ok:=s.rooms[k];ok{return nil,fmt.Errorf("duplicate saved channel")};s.rooms[k]=row.networkCommandRoom}
 return s,nil
}
func(s *networkCommandState) admitted(g snowflake.ID)bool{
 return s.registry.allows(g,true)||(s.legacy[g]&&s.registry.allows(g,false))
}
func(s *networkCommandState) roomLocked(k networkCommandKey)networkCommandRoom{
 if r,ok:=s.rooms[k];ok{return r}
 if s.registry.allows(k.guild,false){return s.defaults[k]}
 return networkCommandRoom{}
}
func(s *networkCommandState) room(g snowflake.ID,capture bool)networkCommandRoom{s.mu.RLock();defer s.mu.RUnlock();return s.roomLocked(networkCommandKey{g,capture})}
func(s *networkCommandState) overridden(g snowflake.ID,capture bool)bool{s.mu.RLock();defer s.mu.RUnlock();_,ok:=s.rooms[networkCommandKey{g,capture}];return ok}
func(s *networkCommandState) active(capture bool)map[snowflake.ID]snowflake.ID{
 s.mu.RLock();defer s.mu.RUnlock();out:=map[snowflake.ID]snowflake.ID{}
 for k,r:=range s.rooms{if k.capture==capture&&s.admitted(k.guild){out[k.guild]=r.Channel}}
 return out
}
func(s *networkCommandState) bound(g snowflake.ID,capture bool,ch snowflake.ID)bool{
 s.mu.RLock();defer s.mu.RUnlock()
 r,ok:=s.rooms[networkCommandKey{g,capture}]
 return ok&&ch!=0&&r.Channel==ch&&s.admitted(g)&&s.roomLocked(networkCommandKey{g,!capture}).Channel!=ch
}
func(s *networkCommandState) speaker(g,ch,u snowflake.ID)bool{
 s.mu.RLock();defer s.mu.RUnlock()
 r,ok:=s.rooms[networkCommandKey{g,true}]
 return ok&&r.Channel==ch&&s.admitted(g)&&s.speakerEpoch[g]==s.registry.epoch(g)&&s.speakers[g][u]
}
func(s *networkCommandState) removeSpeaker(g,u snowflake.ID){s.mu.Lock();defer s.mu.Unlock();delete(s.speakers[g],u)}
func(s *networkCommandState) setRoom(g snowflake.ID,capture bool,ch,actor,actorChannel snowflake.ID,admin bool)error{
 s.mu.Lock();defer s.mu.Unlock()
 if !s.admitted(g){return fmt.Errorf("Dieser Server ist nicht für das Schlachtnetz freigegeben.")}
 k:=networkCommandKey{g,capture};old:=s.roomLocked(k)
 if ch!=0&&ch!=actorChannel{return fmt.Errorf("Betritt zuerst den gewünschten Sprachkanal.")}
 if old.Channel!=0&&old.Channel!=ch&&!admin&&old.Owner!=actor&&actorChannel!=old.Channel{return fmt.Errorf("Der Bot wird bereits in einem anderen Sprachkanal genutzt.")}
 if ch!=0&&s.roomLocked(networkCommandKey{g,!capture}).Channel==ch{return fmt.Errorf("Schlachtruf und Schlachtecho brauchen getrennte Sprachkanäle.")}
 if r,ok:=s.rooms[k];ok&&r.Channel==ch{return nil}
 next:=make(map[networkCommandKey]networkCommandRoom,len(s.rooms)+1)
 for k,v:=range s.rooms{next[k]=v};next[k]=networkCommandRoom{ch,actor}
 rows:=make([]networkCommandDisk,0,len(next));for k,v:=range next{rows=append(rows,networkCommandDisk{k.guild,k.capture,v})}
 raw,err:=json.Marshal(rows);if err!=nil{return err};if err=writeNetworkRegistry(s.path,raw);err!=nil{return fmt.Errorf("Kanal konnte nicht gespeichert werden.")}
 s.rooms=next;if capture{delete(s.speakers,g)};return nil
}
func(s *networkCommandState) start(g,ch,u snowflake.ID)error{
 s.mu.Lock();defer s.mu.Unlock()
 r,ok:=s.rooms[networkCommandKey{g,true}]
 if !s.admitted(g)||!ok||ch==0||r.Channel!=ch{return fmt.Errorf("Nutze zuerst /join im gewünschten Sprachkanal.")}
 epoch:=s.registry.epoch(g)
 if s.speakers[g]==nil||s.speakerEpoch[g]!=epoch{s.speakers[g]=map[snowflake.ID]bool{};s.speakerEpoch[g]=epoch}
 s.speakers[g][u]=true;return nil
}
func(s *networkCommandState) stop(g,actor,target snowflake.ID,all,admin bool)error{
 s.mu.Lock();defer s.mu.Unlock()
 r:=s.roomLocked(networkCommandKey{g,true})
 if (all||target!=actor)&&!admin&&r.Owner!=actor{return fmt.Errorf("Nur der Sitzungsstarter oder ein Server-Admin kann andere Sprecher stoppen.")}
 if all{delete(s.speakers,g)}else{delete(s.speakers[g],target)};return nil
}
func(s *networkCommandState) activeSpeakers(g snowflake.ID)[]snowflake.ID{
 s.mu.RLock();defer s.mu.RUnlock();out:=[]snowflake.ID{};if !s.admitted(g)||s.speakerEpoch[g]!=s.registry.epoch(g){return out};for u:=range s.speakers[g]{out=append(out,u)};return out
}
