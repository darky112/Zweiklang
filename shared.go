package main

import (
 "context"
 "crypto/rand"
 "encoding/base64"
 "encoding/json"
 "net/http"
 "strings"
 "sync"
 "time"
 "unicode"
 "unicode/utf8"

 "github.com/gorilla/websocket"
 qrcode "github.com/skip2/go-qrcode"
)

type seat struct {
 microphone
 id int
 name string
 approved bool
 expires time.Time
 send chan any
 cancel context.CancelFunc
}
type participant struct {
 ID int
 Name string
 Mic,Approved bool
}
type roster struct {
 Type string
 People []participant
 Active int
 Locked bool
}
type invitation struct {Type,Link,Image string}
type sharedRoom struct {
 mu sync.Mutex
 ctx context.Context
 cancel context.CancelFunc
 app *app
 seats []*seat
 next,active int
 token string
 until time.Time
 locked,changed bool
 updates chan struct{}
 mode string
}
func validName(s string)bool{
 return strings.TrimSpace(s)!="" && utf8.RuneCountInString(s)<=24 && strings.IndexFunc(s, func(r rune)bool{return !unicode.IsPrint(r)})<0
}

func (r *sharedRoom) rotate() invitation {
 if r.token!="" { r.app.invites.Delete(r.token);r.token="" }
 inv:=invitation{Type:"invite"}
 if !r.locked && r.ctx.Err()==nil {
  r.token=rand.Text()
  r.until=time.Now().Add(time.Minute)
  r.app.invites.Store(r.token,r)
  inv.Link=r.app.origin+"/join#"+r.token
  png,_:=qrcode.Encode(inv.Link,qrcode.Medium,300)
  inv.Image="data:image/png;base64,"+base64.StdEncoding.EncodeToString(png)
 }
 return inv
}
func (r *sharedRoom) close(){
 r.cancel()
 r.mu.Lock()
 defer r.mu.Unlock()
 r.app.invites.Delete(r.token)
}
func (r *sharedRoom) remove(p *seat){
 r.mu.Lock()
 defer r.mu.Unlock()
 for i,other:=range r.seats {
  if other==p {r.seats=append(r.seats[:i],r.seats[i+1:]...);r.changed=true;break}
 }
}
func (p *seat) offer(m any){
 select {case p.send<-m:default:p.cancel()}
}
func (r *sharedRoom) broadcast(m any){
 for _,p:=range r.seats[1:] {if p.approved {p.offer(m)}}
}
func (r *sharedRoom) publish(m message){
 r.mu.Lock()
 defer r.mu.Unlock()
 r.broadcast(m)
}
func (r *sharedRoom) state() roster {
 r.mu.Lock()
 defer r.mu.Unlock()
 r.changed=false
 state:=roster{Type:"roster",Active:r.active,Locked:r.locked}
 for _,p:=range r.seats{
  if p.approved { state.People=append(state.People,participant{p.id,p.name,p.frames!=nil,true}) }
 }
 r.broadcast(state)
 for _,p:=range r.seats{
  if !p.approved {state.People=append(state.People,participant{p.id,p.name,p.frames!=nil,false})}
 }
 return state
}
func (r *sharedRoom) manage(c control) *invitation{
 r.mu.Lock()
 defer r.mu.Unlock()
 switch c.Type{
 case "host":
  if validName(c.Lang){r.seats[0].name=c.Lang;r.changed=true}
 case "lock","unlock":
  lock:=c.Type=="lock"
  if lock==r.locked {return nil}
  r.locked=lock
  r.changed=true
  if lock {for _,p:=range r.seats[1:] {if !p.approved {p.expires=time.Time{};p.cancel()}}}
  invite:=r.rotate()
  return &invite
 case "allow","remove":
  for _,p:=range r.seats[1:]{
   if int64(p.id)!=c.ID {continue}
   if c.Type=="remove" {
    p.approved=false;p.expires=time.Time{};p.cancel()
   } else if !r.locked && !p.approved && time.Now().Before(p.expires){
    p.approved=true
    p.offer(message{Type:"ready"})
   }
   r.changed=true
  }
 }
 return nil
}

func (a *app) guest(w http.ResponseWriter,req *http.Request) {
 spec,ok:=parseSpec(req)
 if !ok || req.Header.Get("Origin")!=a.origin {http.Error(w,"Zugriff verweigert",403);return}
 // Bound connections that have not yet presented a valid invitation.
 select {case a.joining<-struct{}{}:default:http.Error(w,"Bitte später versuchen",429);return}
 defer func(){<-a.joining}()
 up:=websocket.Upgrader{CheckOrigin:func(r *http.Request)bool{return r.Header.Get("Origin")==a.origin}}
 ws,err:=up.Upgrade(w,req,nil)
 if err!=nil{return}
 defer ws.Close()
 write:=func(v any)bool{ws.SetWriteDeadline(time.Now().Add(2*time.Second));return ws.WriteJSON(v)==nil}
 reject:=func(){write(message{Type:"error",Text:"Einladung abgelaufen, gesperrt oder Tisch voll. Bitte neuen QR-Code scannen."})}
 ws.SetReadLimit(512)
 ws.SetReadDeadline(time.Now().Add(6*time.Second))
 var hello struct{Token,Name string;Mic bool}
 if ws.ReadJSON(&hello)!=nil || !validName(hello.Name){reject();return}
 raw,ok:=a.invites.Load(hello.Token)
 if !ok {reject();return}
 r:=raw.(*sharedRoom)
 r.mu.Lock()
 if r.token!=hello.Token || r.locked || len(r.seats)>=8 || !time.Now().Before(r.until) || r.ctx.Err()!=nil || req.URL.Query().Get("mode")!=r.mode {
  r.mu.Unlock();reject();return
 }
 ctx,cancel:=context.WithCancel(r.ctx)
 defer cancel()
 r.next++
 p:=&seat{id:r.next,name:hello.Name,expires:r.until,send:make(chan any,32),cancel:cancel}
 if hello.Mic { p.frames=make(chan []byte,20) }
 r.seats=append(r.seats,p)
 r.changed=true
 r.mu.Unlock()
 defer r.remove(p)
 if !write(message{Type:"waiting",ID:int64(p.id)}){return}
 go func(){
  defer cancel()
  start:=time.Now()
  frames,controls:=0,0
  for {
   ws.SetReadLimit(int64(2*spec.rate/50))
   ws.SetReadDeadline(time.Now().Add(8*time.Second))
   kind,b,err:=ws.ReadMessage()
   if err!=nil || ctx.Err()!=nil {return}
   if kind==websocket.TextMessage {
    var cmd control
    controls++
    if controls>12+int(time.Since(start)/time.Second)*3 || json.Unmarshal(b,&cmd)!=nil || cmd.Type!="ping"{return}
    continue
   }
   r.mu.Lock()
   allowed:=p.approved && p.frames!=nil
   r.mu.Unlock()
   frames++
   if !allowed || len(b)!=2*spec.rate/50 || frames>50+int(time.Since(start)/(20*time.Millisecond)){return}
   select {case p.frames<-b:default:return}
  }
 }()
 tick:=time.NewTicker(2*time.Second)
 defer tick.Stop()
 for {
  select{
  case <-ctx.Done():return
  case <-tick.C:
   r.mu.Lock()
   expired:=!p.approved && !time.Now().Before(p.expires)
   r.mu.Unlock()
   if expired {reject();return}
   if !write(message{Type:"alive"}){return}
  case m:=<-p.send:
   if ctx.Err()!=nil || !write(m){return}
  }
 }
}
