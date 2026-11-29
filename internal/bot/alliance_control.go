package bot

import (
 "context"
 "crypto/subtle"
 "encoding/json"
 "errors"
 "fmt"
 "log/slog"
 "net"
 "net/http"
 "os"
 "io"
 "path/filepath"
 "strings"
 "sync"
 "time"

 "github.com/disgoorg/snowflake/v2"
 "github.com/sealbro/go-discord-caller/internal/ally"
 "github.com/sealbro/go-discord-caller/internal/guild"
 "github.com/sealbro/go-discord-caller/internal/manager"
)

// Alliance control is deliberately disabled unless the operator configures a
// separate secret, a fixed host guild and an explicitly approved guest list.
// The HTTP listener must sit behind a TLS-terminating reverse proxy.
type allianceController struct {
 manager ManagerService
 ctx context.Context
 host snowflake.ID
 guests []snowflake.ID
 secret string
 mu sync.Mutex
 phase string
 message string
}

type allianceGuildView struct {
 ID string `json:"id"`
 Name string `json:"name"`
 Ready bool `json:"ready"`
 Active bool `json:"active"`
 Connected bool `json:"connected"`
 Speakers int `json:"speakers"`
}

type allianceView struct {
 Phase string `json:"phase"`
 Message string `json:"message"`
 Host allianceGuildView `json:"host"`
 Guests []allianceGuildView `json:"guests"`
}

func allianceGuildConfig() (snowflake.ID, []snowflake.ID, error) {
 host, err := snowflake.Parse(strings.TrimSpace(os.Getenv("ALLIANCE_HOST_GUILD_ID")))
 if err != nil || host == 0 { return 0,nil,errors.New("invalid alliance host ID") }
 seen := map[snowflake.ID]bool{host:true}
 guests := make([]snowflake.ID,0)
 for _, raw := range strings.Split(os.Getenv("ALLIANCE_GUEST_GUILD_IDS"), ",") {
  raw = strings.TrimSpace(raw)
  if raw == "" { continue }
  id, err := snowflake.Parse(raw)
  if err != nil || id == 0 { return 0,nil,errors.New("invalid alliance guest ID") }
  if seen[id] { continue }
  seen[id] = true
  guests = append(guests,id)
  if len(guests)>20 { return 0,nil,errors.New("too many alliance guests") }
 }
 persisted,err:=os.ReadFile(alliancePartnerPath())
 if err==nil {
  var ids []string
  if e:=json.Unmarshal(persisted,&ids);e!=nil||ids==nil||len(ids)>20{return 0,nil,errors.New("invalid persisted alliance partners")}
  guests=make([]snowflake.ID,0,len(ids))
  seen=map[snowflake.ID]bool{host:true}
  for _,raw:=range ids {
   id,e:=snowflake.Parse(raw)
   if e!=nil||id==0||seen[id]{return 0,nil,errors.New("invalid persisted alliance partner ID")}
   seen[id]=true
   guests=append(guests,id)
  }
 }else if !errors.Is(err,os.ErrNotExist){return 0,nil,err}
 return host,guests,nil
}

func alliancePartnerPath() string {
 if p:=os.Getenv("ALLIANCE_PARTNERS_PATH");p!=""{return p}
 p:=os.Getenv("STORE_PATH")
 if p==""{p="store.yaml"}
 return filepath.Join(filepath.Dir(p),"alliance-partners.json")
}

func persistAlliancePartners(ids []snowflake.ID) error {
 values:=make([]string,0,len(ids))
 for _,id:=range ids {values=append(values,id.String())}
 data,err:=json.Marshal(values)
 if err!=nil{return err}
 path:=alliancePartnerPath()
 f,err:=os.CreateTemp(filepath.Dir(path),".alliance-partners-*")
 if err!=nil{return err}
 defer os.Remove(f.Name())
 if _,err=f.Write(data);err!=nil{_ = f.Close();return err}
 if err=f.Sync();err!=nil{_ = f.Close();return err}
 if err=f.Close();err!=nil{return err}
 return os.Rename(f.Name(),path)
}

func (c *allianceController) partnerIDs() []snowflake.ID {
 c.mu.Lock()
 defer c.mu.Unlock()
 return append([]snowflake.ID(nil),c.guests...)
}

func (c *allianceController) changePartner(action,raw string) (int,string) {
 id,err:=snowflake.Parse(raw)
 if err!=nil||id==0||id==c.host||id.String()!=raw{return 400,"Ungültige Partner-Server-ID."}
 c.mu.Lock()
 defer c.mu.Unlock()
 if c.phase=="starting"||c.phase=="stopping"||c.manager.SetupLocked(c.host)||c.manager.GetStatus(c.host).HasActiveSession(){return 409,"Bitte zuerst die Übertragung beenden."}
 if c.manager.SetupLocked(id)||c.manager.GetStatus(id).HasActiveSession(){return 409,"Partner hat eine aktive Sitzung."}
 next:=append([]snowflake.ID{},c.guests...)
 found:=-1
 for i,v:=range next{if v==id{found=i;break}}
 if action=="partner_add" {
  if found>=0{return 200,"Partner bereits vorhanden."}
  if len(next)>=20{return 400,"Maximal 20 Partnerserver."}
  c.manager.EnsureGuildReady(id)
  st:=c.manager.GetStatus(id)
  ready,_,_:=st.SpeakerCounts()
  if st.GuildName==""||ready==0||len(c.manager.CheckGuildChannelAccess(id))>0{return 409,"Bots und Empfangskanal zuerst einrichten."}
  next=append(next,id)
 }else{
  if found<0{return 200,"Partner bereits entfernt."}
  next=append(next[:found],next[found+1:]...)
 }
 if err:=persistAlliancePartners(next);err!=nil{
  slog.Error("alliance partner save failed","err",err)
  return 500,"Partnerliste konnte nicht gespeichert werden."
 }
 c.guests=next
 c.message="Partnerliste gespeichert."
 return 200,""
}


func startAllianceControl(ctx context.Context, m ManagerService) func() {
 key := os.Getenv("ALLIANCE_CONTROL_KEY")
 if key == "" { return func(){} }
 if len(key)<32 { slog.Error("alliance control disabled: secret too short"); return func(){} }
 host, guests, err := allianceGuildConfig()
 if err != nil { slog.Error("alliance control disabled", "err",err); return func(){} }
 port := os.Getenv("ALLIANCE_CONTROL_PORT")
 if port=="" { port=os.Getenv("PORT") }
 if port=="" { port="8080" }
 listener,err:=net.Listen("tcp",":"+port)
 if err!=nil { slog.Error("alliance control listener failed","err",err); return func(){} }
 c:=&allianceController{manager:m,ctx:ctx,host:host,guests:guests,secret:key,phase:"idle"}
 mux:=http.NewServeMux()
 mux.HandleFunc("/voice-connect/v1/control",c.serve)
 srv:=&http.Server{Handler:mux,ReadHeaderTimeout:5*time.Second,ReadTimeout:8*time.Second,WriteTimeout:12*time.Second,IdleTimeout:30*time.Second,MaxHeaderBytes:8192}
 go func(){ if err:=srv.Serve(listener);err!=nil&&!errors.Is(err,http.ErrServerClosed){slog.Error("alliance control stopped","err",err)} }()
 slog.Info("alliance control listening","port",port,"guests",len(guests))
 return func(){ _=srv.Close() }
}

func allianceJSON(w http.ResponseWriter,status int,value any) {
 w.Header().Set("Content-Type","application/json")
 w.Header().Set("Cache-Control","no-store")
 w.Header().Set("X-Content-Type-Options","nosniff")
 w.WriteHeader(status)
 _=json.NewEncoder(w).Encode(value)
}

func (c *allianceController) serve(w http.ResponseWriter,r *http.Request) {
 if r.Method!=http.MethodPost { allianceJSON(w,405,map[string]string{"error":"Method not allowed"});return }
 if subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")),[]byte("Bearer "+c.secret))!=1 {
  allianceJSON(w,403,map[string]string{"error":"Access denied"});return
 }
 if c.ctx.Err()!=nil { allianceJSON(w,503,map[string]string{"error":"Bot is shutting down"});return }
 r.Body=http.MaxBytesReader(w,r.Body,1024)
 var req struct{ Action string `json:"action"`; GuildID string `json:"guildId,omitempty"` }
 d:=json.NewDecoder(r.Body)
 d.DisallowUnknownFields()
 if err:=d.Decode(&req);err!=nil { allianceJSON(w,400,map[string]string{"error":"Invalid request"});return }
 if d.Decode(new(any))!=io.EOF { allianceJSON(w,400,map[string]string{"error":"Invalid request"});return }
 switch req.Action {
 case "status":
  allianceJSON(w,200,c.snapshot())
 case "partner_add","partner_remove":
  status,message:=c.changePartner(req.Action,req.GuildID)
  if status!=200 {allianceJSON(w,status,map[string]string{"error":message});return}
  allianceJSON(w,200,c.snapshot())
 case "start","stop":
  c.mu.Lock()
  if c.phase=="starting"||c.phase=="stopping" {
   c.mu.Unlock()
   allianceJSON(w,409,map[string]string{"error":"Eine Aktion läuft bereits."});return
  }
  if req.Action=="start" { c.phase="starting"; c.message="Übertragung wird verbunden." } else { c.phase="stopping"; c.message="Übertragung wird beendet." }
  c.mu.Unlock()
  go c.run(req.Action)
  allianceJSON(w,202,c.snapshot())
 default:
  allianceJSON(w,400,map[string]string{"error":"Invalid action"})
 }
}

func (c *allianceController) snapshot() allianceView {
 c.mu.Lock()
 phase,message:=c.phase,c.message
 guests:=append([]snowflake.ID(nil),c.guests...)
 c.mu.Unlock()
 h:=c.manager.GetStatus(c.host)
 hostActive:=h.Session!=nil&&!h.Session.IsGuest
 if phase!="starting"&&phase!="stopping" {
  if hostActive { phase="live" } else { phase="idle" }
 }
 ready,_,_:=h.SpeakerCounts()
 _,ownerBound:=h.BoundChannels[h.OwnerUserID]
 host:=allianceGuildView{ID:c.host.String(),Name:h.GuildName,Ready:h.GuildName!=""&&ready>0&&ownerBound&&h.CallerRoleID!=nil,Active:h.HasActiveSession(),Connected:hostActive}
 if h.Session!=nil { host.Speakers=len(h.Session.Speakers) }
 result:=allianceView{Phase:phase,Message:message,Host:host,Guests:make([]allianceGuildView,0,len(guests))}
 for _,id:=range guests {
  s:=c.manager.GetStatus(id)
  n,_,_:=s.SpeakerCounts()
  v:=allianceGuildView{ID:id.String(),Name:s.GuildName,Ready:s.GuildName!=""&&n>0,Active:s.HasActiveSession()}
  if s.Session!=nil {
   v.Speakers=len(s.Session.Speakers)
   v.Connected=hostActive&&s.Session.IsGuest&&s.Session.AllyCode==h.Session.AllyCode&&v.Speakers>0
  }
  result.Guests=append(result.Guests,v)
 }
 return result
}

func (c *allianceController) run(action string) {
 message:="Aktion fehlgeschlagen. Bitte Discord-Status prüfen."
 defer func(){c.mu.Lock();c.phase="idle";c.message=message;c.mu.Unlock()}()
 c.manager.EnsureGuildReady(c.host)
 h:=c.manager.GetStatus(c.host)
 if h.GuildName=="" {message="Host-Server nicht erreichbar.";return}
 if h.Session!=nil&&h.Session.IsGuest {message="Host ist bereits Gast einer anderen Übertragung.";return}
 if action=="stop" {
  ctx,cancel:=context.WithTimeout(c.ctx,30*time.Second)
  defer cancel()
  if err:=c.manager.StopVoiceRaid(ctx,c.host);err!=nil&&!errors.Is(err,manager.ErrNoActiveSession) {
   slog.Warn("alliance control stop failed","err",err);return
  }
  message="Übertragung beendet."
  return
 }
 var code ally.Code
 if h.Session!=nil {
  if h.Session.Mode!=guild.RaidModeOneCaller {message="Aktive Übertragung verwendet einen anderen Modus. Bitte zuerst beenden.";return}
  code=ally.Code(h.Session.AllyCode)
 } else {
  if c.manager.SetupLocked(c.host) {message="Host wird gerade verbunden oder getrennt.";return}
  if len(c.manager.CheckGuildChannelAccess(c.host))>0 {message="Discord-Kanalberechtigungen des Hosts prüfen.";return}
  sessionCtx,cancel:=context.WithCancel(c.ctx)
  var err error
  code,err=c.manager.StartVoiceRaid(sessionCtx,c.host,cancel,guild.RaidModeOneCaller)
  if err!=nil {
   cancel()
   slog.Warn("alliance control start failed","err",err)
   message="Host konnte nicht starten. Rollen, Sprachkanäle und Bot-Rechte prüfen."
   return
  }
 }
 if code=="" {message="Host ohne Relay-Code. Discord-Status prüfen.";return}
 joined,failed:=joinApprovedAllianceGuests(c.ctx,c.manager,c.host,c.partnerIDs(),code)
 message=fmt.Sprintf("Host gestartet. %d Empfängerserver verbunden, %d nicht verbunden.",joined,failed)
}

// Reuse the same manager and permission checks as Discord /start.
// No guest audio is captured. Only operator-approved, already configured
// servers can be joined; another raid is never displaced.
func joinApprovedAllianceGuests(ctx context.Context,m ManagerService,host snowflake.ID,guests []snowflake.ID,code ally.Code)(int,int){
 joined,failed:=0,0
 for _,id:=range guests {
  if id==host {continue}
  if ctx.Err()!=nil {break}
  currentHost:=m.GetStatus(host)
  if currentHost.Session==nil||currentHost.Session.IsGuest||currentHost.Session.AllyCode!=string(code) {break}
  m.EnsureGuildReady(id)
  status:=m.GetStatus(id)
  if status.Session!=nil {
   if status.Session.IsGuest&&status.Session.AllyCode==string(code)&&len(status.Session.Speakers)>0 {joined++}else{failed++}
   continue
  }
  ready,_,_:=status.SpeakerCounts()
  if status.GuildName==""||ready==0||m.SetupLocked(id)||len(m.CheckGuildChannelAccess(id))>0 {failed++;continue}
  guestCtx,cancel:=context.WithCancel(ctx)
  if _,err:=m.JoinSession(guestCtx,id,cancel,guild.RaidModeAllyListener,code);err!=nil {
   cancel();failed++;slog.Warn("alliance automatic guest join failed","guildID",id.String(),"err",err);continue
  }
  state:=m.GetStatus(id)
  if state.Session!=nil&&state.Session.IsGuest&&state.Session.AllyCode==string(code)&&len(state.Session.Speakers)>0 {joined++}else{failed++}
 }
 return joined,failed
}
