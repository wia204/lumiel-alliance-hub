package bot

import (
 "context"
 "crypto/subtle"
 "encoding/json"
 "errors"
 "fmt"
 "io"
 "log/slog"
 "net"
 "net/http"
 "os"
 "path/filepath"
 "sort"
 "strings"
 "sync"
 "time"

 "github.com/disgoorg/snowflake/v2"
)

// A decision is true for an approved self-service guild, false for a revoked
// guild. Runtime decisions override environment defaults and fixed legacy
// bindings, so a revocation survives both restart and redeployment.
type networkPartnerRegistry struct {
 mu sync.RWMutex
 path string
 defaults map[snowflake.ID]bool
 decisions map[snowflake.ID]bool
 epochs map[snowflake.ID]uint64
}

func openNetworkPartnerRegistry(path string, defaults map[snowflake.ID]bool) (*networkPartnerRegistry,error) {
 r := &networkPartnerRegistry{path:path,defaults:make(map[snowflake.ID]bool),decisions:make(map[snowflake.ID]bool),epochs:make(map[snowflake.ID]uint64)}
 for id,v:=range defaults {r.defaults[id]=v}
 data,err:=os.ReadFile(path)
 if errors.Is(err,os.ErrNotExist) {return r,nil}
 if err!=nil {return nil,err}
 if len(data)>65536 {return nil,fmt.Errorf("partner registry too large")}
 var stored map[string]bool
 if err:=json.Unmarshal(data,&stored);err!=nil || stored==nil {return nil,fmt.Errorf("invalid partner registry")}
 if len(stored)>500 {return nil,fmt.Errorf("too many partner registry entries")}
 for raw,v:=range stored {
  id,err:=snowflake.Parse(raw)
  if err!=nil || id==0 || id.String()!=raw {return nil,fmt.Errorf("invalid stored guild ID")}
  r.decisions[id]=v
 }
 return r,nil
}

func (r *networkPartnerRegistry) snapshot() map[snowflake.ID]bool {
 r.mu.RLock()
 defer r.mu.RUnlock()
 out:=make(map[snowflake.ID]bool,len(r.defaults)+len(r.decisions))
 for id,v:=range r.defaults {out[id]=v}
 for id,v:=range r.decisions {out[id]=v}
 return out
}

// Legacy channels may only remain active for guilds with no explicit
// decision. Self-service channels require an affirmative decision.
func (r *networkPartnerRegistry) allows(id snowflake.ID,selfService bool) bool {
 r.mu.RLock()
 defer r.mu.RUnlock()
 v,ok:=r.decisions[id]
 if !ok {v,ok=r.defaults[id]}
 if selfService {return ok && v}
 return !ok
}

func(r *networkPartnerRegistry) epoch(id snowflake.ID)uint64{r.mu.RLock();defer r.mu.RUnlock();return r.epochs[id]}

func (r *networkPartnerRegistry) set(id snowflake.ID,approved bool) error {
 if id==0 {return fmt.Errorf("invalid guild ID")}
 r.mu.Lock()
 defer r.mu.Unlock()
 if v,ok:=r.decisions[id];ok&&v==approved {return nil}
 next:=make(map[snowflake.ID]bool,len(r.decisions)+1)
 for k,v:=range r.decisions {next[k]=v}
 next[id]=approved
 if len(next)>500 {return fmt.Errorf("partner registry capacity reached")}
 merged:=make(map[snowflake.ID]bool,len(r.defaults)+len(next))
 for k,v:=range r.defaults {merged[k]=v}
 for k,v:=range next {merged[k]=v}
 count:=0
 for _,v:=range merged {if v {count++}}
 if count>100 {return fmt.Errorf("too many approved partners")}
 wire:=make(map[string]bool,len(next))
 for k,v:=range next {wire[k.String()]=v}
 data,err:=json.MarshalIndent(wire,"","  ")
 if err!=nil{return err}
 if err:=writeNetworkRegistry(r.path,data);err!=nil{return err}
 // Publish only after successful atomic persistence.
 r.decisions=next
 r.epochs[id]++
 return nil
}

func writeNetworkRegistry(path string,data []byte) error {
 dir:=filepath.Dir(path)
 if err:=os.MkdirAll(dir,0700);err!=nil {return err}
 tmp,err:=os.CreateTemp(dir,".network-partners-*")
 if err!=nil{return err}
 name:=tmp.Name()
 defer os.Remove(name)
 if _,err:=tmp.Write(data);err!=nil{_ = tmp.Close();return err}
 if err:=tmp.Sync();err!=nil{_ = tmp.Close();return err}
 if err:=tmp.Close();err!=nil{return err}
 return os.Rename(name,path)
}

type networkPartnerEntry struct {
 GuildID string `json:"guildId"`
 Mode string `json:"mode"`
}
func (r *networkPartnerRegistry) entries(legacy map[snowflake.ID]bool) []networkPartnerEntry {
 modes:=make(map[snowflake.ID]string)
 for id:=range legacy {modes[id]="legacy"}
 for id,v:=range r.snapshot() {
  modes[id]="revoked"
  if v {modes[id]="approved"}
 }
 out:=make([]networkPartnerEntry,0,len(modes))
 for id,mode:=range modes {out=append(out,networkPartnerEntry{id.String(),mode})}
 sort.Slice(out,func(i,j int)bool{return out[i].GuildID<out[j].GuildID})
 return out
}

type networkPartnerController struct {
 ctx context.Context
 secret string
 registry *networkPartnerRegistry
 legacy map[snowflake.ID]bool
}

func (c networkPartnerController) serve(w http.ResponseWriter,r *http.Request) {
 if r.Method!=http.MethodPost {allianceJSON(w,405,map[string]string{"error":"Method not allowed"});return}
 if len(c.secret)<32 || subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")),[]byte("Bearer "+c.secret))!=1 {
  allianceJSON(w,403,map[string]string{"error":"Access denied"});return
 }
 if c.ctx.Err()!=nil {allianceJSON(w,503,map[string]string{"error":"Service stopping"});return}
 r.Body=http.MaxBytesReader(w,r.Body,1024)
 var req struct{Action string `json:"action"`;GuildID string `json:"guildId,omitempty"`}
 d:=json.NewDecoder(r.Body);d.DisallowUnknownFields()
 if err:=d.Decode(&req);err!=nil {allianceJSON(w,400,map[string]string{"error":"Invalid request"});return}
 if err:=d.Decode(new(any));err!=io.EOF {allianceJSON(w,400,map[string]string{"error":"Invalid request"});return}
 switch req.Action {
 case "list":
  if req.GuildID!="" {allianceJSON(w,400,map[string]string{"error":"Invalid request"});return}
 case "approve","revoke":
  raw:=req.GuildID
  id,err:=snowflake.Parse(raw)
  if err!=nil||id==0||len(raw)<17||len(raw)>20||id.String()!=raw {
   allianceJSON(w,400,map[string]string{"error":"Invalid Discord server ID"});return
  }
  if err:=c.registry.set(id,req.Action=="approve");err!=nil{
   slog.Error("partner registry write failed","err",err)
   allianceJSON(w,503,map[string]string{"error":"Partner registry could not be saved"});return
  }
  slog.Info("partner registry changed","guild",id.String(),"action",req.Action)
 default:
  allianceJSON(w,400,map[string]string{"error":"Invalid action"});return
 }
 allianceJSON(w,200,map[string]any{"partners":c.registry.entries(c.legacy)})
}

func startNetworkPartnerControl(ctx context.Context,r *networkPartnerRegistry,legacy map[snowflake.ID]bool)func(){
 key:=os.Getenv("ALLIANCE_CONTROL_KEY")
 if len(key)<32 {
  slog.Warn("partner control disabled: missing or short control key")
  return func(){}
 }
 port:=strings.TrimSpace(os.Getenv("ALLIANCE_CONTROL_PORT"))
 if port==""{port=strings.TrimSpace(os.Getenv("PORT"))}
 if port==""{port="8080"}
 ln,err:=net.Listen("tcp",":"+port)
 if err!=nil{slog.Error("partner control listener failed","err",err);return func(){}}
 controller:=networkPartnerController{ctx:ctx,secret:key,registry:r,legacy:legacy}
 mux:=http.NewServeMux()
 mux.HandleFunc("/voice-connect/v1/partners",controller.serve)
 srv:=&http.Server{Handler:mux,ReadHeaderTimeout:5*time.Second,ReadTimeout:8*time.Second,WriteTimeout:12*time.Second,IdleTimeout:30*time.Second,MaxHeaderBytes:8192}
 go func(){if err:=srv.Serve(ln);err!=nil&&!errors.Is(err,http.ErrServerClosed){slog.Error("partner control stopped","err",err)}}()
 slog.Info("partner control listening","port",port)
 return func(){_ = srv.Close()}
}
