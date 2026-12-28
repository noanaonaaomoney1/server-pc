package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"html/template"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"transparent-device-manager/internal/store"
)

type App struct {
	DB *store.Store
	CookieSecure bool
	mu sync.Mutex
	clients map[*websocket.Conn]bool
}
func New(db *store.Store, secure bool) *App { return &App{DB:db,CookieSecure:secure,clients:map[*websocket.Conn]bool{}} }

func (a *App) RegisterRoutes(m *http.ServeMux) {
	m.HandleFunc("/", a.dashboard)
	m.HandleFunc("/login", a.login)
	m.HandleFunc("/logout", a.logout)
	m.HandleFunc("/api/devices", a.admin(a.devices))
	m.HandleFunc("/api/enrollments", a.admin(a.createEnrollment))
	m.HandleFunc("/api/devices/", a.admin(a.deleteDevice))
	m.HandleFunc("/api/ws", a.admin(a.websocket))
	m.HandleFunc("/api/enroll", a.enroll)
	m.HandleFunc("/api/heartbeat", a.heartbeat)
	m.Handle("/static/", http.StripPrefix("/static/", http.FileServer(http.Dir("dashboard"))))
	m.HandleFunc("/healthz", func(w http.ResponseWriter,r *http.Request){ w.WriteHeader(http.StatusOK); _,_=w.Write([]byte("ok")) })
}
func (a *App) dashboard(w http.ResponseWriter,r *http.Request) {
	if r.URL.Path != "/" { http.NotFound(w,r); return }
	if _,ok:=a.authenticate(r); !ok { http.Redirect(w,r,"/login",http.StatusSeeOther); return }
	http.ServeFile(w,r,"dashboard/index.html")
}
func (a *App) login(w http.ResponseWriter,r *http.Request) {
	if r.Method=="GET" { http.ServeFile(w,r,"dashboard/login.html"); return }
	if r.Method!="POST" { http.Error(w,"method not allowed",405); return }
	r.ParseForm()
	user:=strings.TrimSpace(r.FormValue("username")); pass:=r.FormValue("password")
	token,csrf,err:=a.DB.Login(r.Context(),user,pass)
	if err!=nil { http.Error(w,"ログイン情報が正しくありません",401); return }
	http.SetCookie(w,&http.Cookie{Name:"tdm_session",Value:token,Path:"/",HttpOnly:true,Secure:a.CookieSecure,SameSite:http.SameSiteStrictMode,Expires:time.Now().Add(12*time.Hour)})
	http.SetCookie(w,&http.Cookie{Name:"tdm_csrf",Value:csrf,Path:"/",Secure:a.CookieSecure,SameSite:http.SameSiteStrictMode,Expires:time.Now().Add(12*time.Hour)})
	a.DB.Audit(r.Context(),"admin","login","管理画面ログイン")
	http.Redirect(w,r,"/",http.StatusSeeOther)
}
func (a *App) logout(w http.ResponseWriter,r *http.Request) {
	if c,e:=r.Cookie("tdm_session"); e==nil { a.DB.Logout(r.Context(),c.Value) }
	for _,name:=range []string{"tdm_session","tdm_csrf"} { http.SetCookie(w,&http.Cookie{Name:name,Value:"",Path:"/",MaxAge:-1,HttpOnly:name=="tdm_session",Secure:a.CookieSecure,SameSite:http.SameSiteStrictMode}) }
	http.Redirect(w,r,"/login",http.StatusSeeOther)
}
func (a *App) authenticate(r *http.Request)(string,bool) {
	c,e:=r.Cookie("tdm_session"); if e!=nil{return "",false}
	csrf,ok:=a.DB.Session(r.Context(),c.Value); return csrf,ok
}
func (a *App) admin(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter,r *http.Request) {
		csrf,ok:=a.authenticate(r); if !ok { http.Error(w,"unauthorized",401); return }
		if r.Method!="GET" && r.Method!="HEAD" {
			c,_:=r.Cookie("tdm_csrf")
			if c==nil || c.Value=="" || c.Value!=csrf || r.Header.Get("X-CSRF-Token")!=csrf { http.Error(w,"csrf validation failed",403); return }
		}
		next(w,r)
	}
}
func jsonOut(w http.ResponseWriter,v any){ w.Header().Set("Content-Type","application/json"); _=json.NewEncoder(w).Encode(v) }
func (a *App) devices(w http.ResponseWriter,r *http.Request) {
	if r.Method!="GET"{http.Error(w,"method not allowed",405);return}
	ds,err:=a.DB.Devices(r.Context()); if err!=nil{http.Error(w,"database error",500);return}
	jsonOut(w,map[string]any{"devices":ds})
}
func (a *App) createEnrollment(w http.ResponseWriter,r *http.Request) {
	if r.Method!="POST"{http.Error(w,"method not allowed",405);return}
	token,err:=a.DB.CreateEnrollment(r.Context()); if err!=nil{http.Error(w,"could not create code",500);return}
	a.DB.Audit(r.Context(),"admin","create_enrollment","30分有効の一回限り登録コード")
	jsonOut(w,map[string]any{"code":token,"expires_in_seconds":1800})
}
func (a *App) deleteDevice(w http.ResponseWriter,r *http.Request) {
	if r.Method!="DELETE"{http.Error(w,"method not allowed",405);return}
	id:=strings.TrimPrefix(r.URL.Path,"/api/devices/")
	if id=="" || strings.Contains(id,"/"){http.Error(w,"invalid device id",400);return}
	if err:=a.DB.RevokeDevice(r.Context(),id);err!=nil{http.Error(w,"database error",500);return}
	a.DB.Audit(r.Context(),"admin","revoke_device","device_id="+id)
	w.WriteHeader(204)
}
func (a *App) enroll(w http.ResponseWriter,r *http.Request) {
	if r.Method!="POST"{http.Error(w,"method not allowed",405);return}
	var in struct{Code string `json:"code"`; Name string `json:"name"`; Version string `json:"app_version"`; Consent bool `json:"consent"`}
	if err:=json.NewDecoder(http.MaxBytesReader(w,r.Body,16*1024)).Decode(&in);err!=nil{http.Error(w,"invalid JSON",400);return}
	id,tok,err:=a.DB.Enroll(r.Context(),in.Code,in.Name,in.Version,in.Consent)
	if err!=nil{http.Error(w,err.Error(),400);return}
	a.DB.Audit(r.Context(),"device:"+id,"enroll","利用者が登録に同意")
	jsonOut(w,map[string]string{"device_id":id,"device_token":tok})
	a.broadcast()
}
func (a *App) heartbeat(w http.ResponseWriter,r *http.Request) {
	if r.Method!="POST"{http.Error(w,"method not allowed",405);return}
	token:=strings.TrimPrefix(r.Header.Get("Authorization"),"Bearer ")
	if token==""{http.Error(w,"missing bearer token",401);return}
	var in struct{Version string `json:"app_version"`}
	if err:=json.NewDecoder(http.MaxBytesReader(w,r.Body,4*1024)).Decode(&in);err!=nil{http.Error(w,"invalid JSON",400);return}
	if len(in.Version)>40{http.Error(w,"version too long",400);return}
	if err:=a.DB.Heartbeat(r.Context(),token,in.Version);err!=nil{http.Error(w,"unauthorized device",401);return}
	w.WriteHeader(204); a.broadcast()
}
var upgrader=websocket.Upgrader{CheckOrigin:func(r *http.Request)bool{return r.Header.Get("Origin")=="" || strings.HasPrefix(r.Header.Get("Origin"),"https://") || strings.HasPrefix(r.Header.Get("Origin"),"http://localhost")}}
func (a *App) websocket(w http.ResponseWriter,r *http.Request) {
	conn,err:=upgrader.Upgrade(w,r,nil); if err!=nil{return}
	a.mu.Lock();a.clients[conn]=true;a.mu.Unlock()
	defer func(){a.mu.Lock();delete(a.clients,conn);a.mu.Unlock();conn.Close()}()
	ticker:=time.NewTicker(25*time.Second);defer ticker.Stop()
	for { select { case <-r.Context().Done():return; case <-ticker.C:
		ds,e:=a.DB.Devices(context.Background());if e!=nil{return}
		conn.SetWriteDeadline(time.Now().Add(5*time.Second));if e=conn.WriteJSON(map[string]any{"devices":ds});e!=nil{return}
	} }
}
func (a *App) broadcast() {
	a.mu.Lock();defer a.mu.Unlock()
	ds,err:=a.DB.Devices(context.Background());if err!=nil{return}
	for c:=range a.clients { c.SetWriteDeadline(time.Now().Add(3*time.Second));if err:=c.WriteJSON(map[string]any{"devices":ds});err!=nil{c.Close();delete(a.clients,c)} }
}
var _ = sql.ErrNoRows
var _ = errors.New
var _ = template.HTMLEscapeString
var _ = log.Printf
