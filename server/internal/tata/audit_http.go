package tata

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"io"
	"log"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"tata/server/internal/readingflow"
)

type traceKey struct{}
type ipKey struct{}
type llmBoxKey struct{}

type llmBox struct {
	id atomic.Value // string
}

func (b *llmBox) set(id string) {
	if b == nil || strings.TrimSpace(id) == "" {
		return
	}
	if cur, _ := b.id.Load().(string); cur != "" {
		return
	}
	b.id.Store(id)
}

func (b *llmBox) get() string {
	if b == nil {
		return ""
	}
	v, _ := b.id.Load().(string)
	return v
}

var traceToken = regexp.MustCompile(`^[A-Za-z0-9._:-]{8,80}$`)

func newTraceID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return strconv.FormatInt(time.Now().UnixNano(), 36)
	}
	return hex.EncodeToString(b[:])
}

func withTrace(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, traceKey{}, id)
}

func traceFrom(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	id, _ := ctx.Value(traceKey{}).(string)
	return id
}

func withIP(ctx context.Context, ip string) context.Context {
	return context.WithValue(ctx, ipKey{}, ip)
}

func ipFrom(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	ip, _ := ctx.Value(ipKey{}).(string)
	return ip
}

func ensureTrace(ctx context.Context) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	if traceFrom(ctx) != "" {
		return ctx
	}
	return withTrace(ctx, newTraceID())
}

// detachAudit 把请求上的 trace 和客户端 IP 带到脱离请求生命周期的后台任务。
func detachAudit(ctx context.Context) context.Context {
	out := context.Background()
	if id := traceFrom(ctx); id != "" {
		out = withTrace(out, id)
	}
	if ip := ipFrom(ctx); ip != "" {
		out = withIP(out, ip)
	}
	return out
}

func withLLMBox(ctx context.Context, box *llmBox) context.Context {
	return context.WithValue(ctx, llmBoxKey{}, box)
}

func llmBoxFrom(ctx context.Context) *llmBox {
	if ctx == nil {
		return nil
	}
	box, _ := ctx.Value(llmBoxKey{}).(*llmBox)
	return box
}

type statusWriter struct {
	http.ResponseWriter
	status int
	wrote  bool
}

func (s *statusWriter) WriteHeader(code int) {
	if !s.wrote {
		s.status = code
		s.wrote = true
	}
	s.ResponseWriter.WriteHeader(code)
}

func (s *statusWriter) Write(b []byte) (int, error) {
	if !s.wrote {
		s.status = http.StatusOK
		s.wrote = true
	}
	return s.ResponseWriter.Write(b)
}

func (s *statusWriter) Flush() {
	if f, ok := s.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (s *statusWriter) Unwrap() http.ResponseWriter { return s.ResponseWriter }

// ReadFrom lets http.ServeContent use sendfile through the audit wrapper.
func (s *statusWriter) ReadFrom(r io.Reader) (int64, error) {
	if !s.wrote {
		s.status = http.StatusOK
		s.wrote = true
	}
	if rf, ok := s.ResponseWriter.(io.ReaderFrom); ok {
		return rf.ReadFrom(r)
	}
	return io.Copy(struct{ io.Writer }{s.ResponseWriter}, r)
}

func (a *App) auditHTTP(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := strings.TrimSpace(r.Header.Get("X-Trace-Id"))
		if !traceToken.MatchString(id) {
			id = newTraceID()
		}
		ctx := withIP(withTrace(r.Context(), id), clientIP(r))
		r = r.WithContext(ctx)
		w.Header().Set("X-Trace-Id", id)
		sw := &statusWriter{ResponseWriter: w}
		start := time.Now()
		if a.allowRequest(sw, r) {
			next.ServeHTTP(sw, r)
		}
		a.writeAccessLog(r, sw.status, time.Since(start))
	})
}

func (a *App) writeAccessLog(r *http.Request, status int, cost time.Duration) {
	if a == nil || a.Store == nil || r == nil {
		return
	}
	if status == 0 {
		status = http.StatusOK
	}
	ua := r.UserAgent()
	if len(ua) > 512 {
		ua = ua[:512]
	}
	var user any
	if id := a.peekUserID(r); id > 0 {
		user = id
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_, err := a.Store.Exec(ctx, `INSERT INTO access_logs(trace_id, client_ip, user_agent, method, path, status, cost_ms, user_id)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`,
		traceFrom(r.Context()), ipFrom(r.Context()), ua, r.Method, r.URL.Path, status, int(cost.Milliseconds()), user)
	if err != nil {
		log.Printf("access log: %v", err)
	}
}

func (a *App) peekUserID(r *http.Request) int64 {
	if a == nil || len(a.JWTSecret) == 0 || r == nil {
		return 0
	}
	h := r.Header.Get("Authorization")
	if !strings.HasPrefix(h, "Bearer ") {
		return 0
	}
	tok, err := jwt.Parse(strings.TrimPrefix(h, "Bearer "), func(t *jwt.Token) (any, error) {
		if t.Method != jwt.SigningMethodHS256 {
			return nil, authFail{}
		}
		return a.JWTSecret, nil
	})
	if err != nil || !tok.Valid {
		return 0
	}
	claims, _ := tok.Claims.(jwt.MapClaims)
	switch v := claims["sub"].(type) {
	case float64:
		return int64(v)
	case string:
		n, _ := strconv.ParseInt(v, 10, 64)
		return n
	default:
		return 0
	}
}

func (a *App) recordAuth(ctx context.Context, actorKind string, actorID int64, action, objectID, detail string) {
	if a == nil || a.Store == nil {
		return
	}
	a.Store.auditAs(ctx, actorID, action, "auth", objectID, detail, actorKind)
}

// recordThirdPartyLoginFail 记下微信或苹果登录失败原因。detail 形如「wechat: 微信授权码无效」。
// 不写授权码、身份令牌和 openid。
func (a *App) recordThirdPartyLoginFail(ctx context.Context, method, account, reason string) {
	reason = strings.TrimSpace(reason)
	detail := method
	if reason != "" {
		detail = method + ": " + reason
	}
	a.recordAuth(ctx, "app_user", 0, "login_fail", account, detail)
	log.Printf("login fail method=%s trace=%s ip=%s reason=%s", method, traceFrom(ctx), ipFrom(ctx), reason)
}

// issueAppAccess 签发 App 访问令牌。失败时写进程日志，调用方再记 login_fail。
func (a *App) issueAppAccess(ctx context.Context, id int64, method string) (string, error) {
	access, err := a.signAccess("app", id, "")
	if err != nil {
		log.Printf("login token issue failed method=%s trace=%s ip=%s user=%d: %v", method, traceFrom(ctx), ipFrom(ctx), id, err)
		return "", err
	}
	if strings.TrimSpace(access) == "" {
		log.Printf("login token empty method=%s trace=%s ip=%s user=%d", method, traceFrom(ctx), ipFrom(ctx), id)
		return "", biz("内部错误")
	}
	return access, nil
}

const aiGenerationKey = "security.ai_generation"

func (a *App) aiGenerationEnabled(ctx context.Context) bool {
	if a == nil || a.Store == nil {
		return true
	}
	var v string
	err := a.Store.QueryRow(ctx, `SELECT value FROM app_config WHERE key=$1`, aiGenerationKey).Scan(&v)
	if err != nil {
		return true
	}
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "off", "false", "0":
		return false
	default:
		return true
	}
}

func (a *App) adminGetTrace(w http.ResponseWriter, r *http.Request) error {
	if _, err := a.adminActor(r, false); err != nil {
		return err
	}
	id := strings.TrimSpace(r.PathValue("traceId"))
	if !traceToken.MatchString(id) {
		return biz("traceId 不正确")
	}
	access, err := a.traceAccessLogs(r.Context(), id)
	if err != nil {
		return err
	}
	calls, err := a.traceAICallLogs(r.Context(), id)
	if err != nil {
		return err
	}
	jobs, err := a.traceAIJobs(r.Context(), id)
	if err != nil {
		return err
	}
	audits, err := a.traceAuditLogs(r.Context(), id)
	if err != nil {
		return err
	}
	writeOK(w, map[string]any{
		"trace_id":     id,
		"access_logs":  access,
		"ai_call_logs": calls,
		"ai_jobs":      jobs,
		"audit_log":    audits,
	})
	return nil
}

func (a *App) traceAccessLogs(ctx context.Context, traceID string) ([]map[string]any, error) {
	rows, err := a.Store.Query(ctx, `SELECT id, client_ip, user_agent, method, path, status, cost_ms, user_id, created_at
		FROM access_logs WHERE trace_id=$1 ORDER BY id LIMIT 200`, traceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var id, status, cost int64
		var ip, ua, method, path string
		var user sql.NullInt64
		var created time.Time
		if err := rows.Scan(&id, &ip, &ua, &method, &path, &status, &cost, &user, &created); err != nil {
			return nil, err
		}
		out = append(out, map[string]any{
			"id": id, "client_ip": ip, "user_agent": ua, "method": method, "path": path,
			"status": status, "cost_ms": cost, "user_id": nullInt(user), "created_at": created,
		})
	}
	return out, rows.Err()
}

func (a *App) traceAICallLogs(ctx context.Context, traceID string) ([]map[string]any, error) {
	rows, err := a.Store.Query(ctx, `SELECT id, llm_request_id, client_ip, user_id, reading_id, job_id, task,
		vendor_name, model_name, user_query, prompt, model_reply, content_audit, status, error_text, cost_ms, created_at
		FROM ai_call_logs WHERE trace_id=$1 ORDER BY id LIMIT 200`, traceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var id, cost int64
		var llmID, ip, task, vendor, model, query, prompt, reply, audit, status, errText string
		var user, reading, job sql.NullInt64
		var created time.Time
		if err := rows.Scan(&id, &llmID, &ip, &user, &reading, &job, &task, &vendor, &model, &query, &prompt, &reply, &audit, &status, &errText, &cost, &created); err != nil {
			return nil, err
		}
		out = append(out, map[string]any{
			"id": id, "llm_request_id": llmID, "client_ip": ip,
			"user_id": nullInt(user), "reading_id": nullInt(reading), "job_id": nullInt(job),
			"task": task, "vendor_name": vendor, "model_name": model,
			"user_query": query, "prompt": prompt, "model_reply": reply,
			"content_audit": audit, "status": status, "error_text": errText,
			"cost_ms": cost, "created_at": created,
		})
	}
	return out, rows.Err()
}

func (a *App) traceAIJobs(ctx context.Context, traceID string) ([]map[string]any, error) {
	rows, err := a.Store.Query(ctx, `SELECT id, kind, reading_id, user_id, status, error_text, result_text, created_at, finished_at
		FROM ai_jobs WHERE trace_id=$1 ORDER BY id LIMIT 200`, traceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var id int64
		var kind, status string
		var reading, user sql.NullInt64
		var errText, result sql.NullString
		var created time.Time
		var finished sql.NullTime
		if err := rows.Scan(&id, &kind, &reading, &user, &status, &errText, &result, &created, &finished); err != nil {
			return nil, err
		}
		out = append(out, map[string]any{
			"id": id, "kind": kind, "reading_id": nullInt(reading), "user_id": nullInt(user),
			"status": status, "error_text": nullString(errText), "result_text": nullString(result),
			"created_at": created, "finished_at": nullTime(finished),
		})
	}
	return out, rows.Err()
}

func (a *App) traceAuditLogs(ctx context.Context, traceID string) ([]map[string]any, error) {
	rows, err := a.Store.Query(ctx, `SELECT id, operator_id, action, object_type, object_id, detail, actor_kind, client_ip, created_at
		FROM audit_log WHERE trace_id=$1 ORDER BY id LIMIT 200`, traceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var id, op int64
		var action, objectType, objectID, detail, actor, ip string
		var created time.Time
		if err := rows.Scan(&id, &op, &action, &objectType, &objectID, &detail, &actor, &ip, &created); err != nil {
			return nil, err
		}
		out = append(out, map[string]any{
			"id": id, "operator_id": op, "action": action, "object_type": objectType,
			"object_id": objectID, "detail": detail, "actor_kind": actor, "client_ip": ip, "created_at": created,
		})
	}
	return out, rows.Err()
}

func (a *App) adminGetAIGeneration(w http.ResponseWriter, r *http.Request) error {
	if _, err := a.adminActor(r, false); err != nil {
		return err
	}
	writeOK(w, map[string]any{"enabled": a.aiGenerationEnabled(r.Context())})
	return nil
}

func (a *App) adminPutAIGeneration(w http.ResponseWriter, r *http.Request) error {
	act, err := a.adminActor(r, true)
	if err != nil {
		return err
	}
	var req struct {
		Enabled *bool `json:"enabled"`
	}
	if err := decode(r, &req); err != nil || req.Enabled == nil {
		return biz("请求字段不正确")
	}
	value := "on"
	if !*req.Enabled {
		value = "off"
	}
	_, err = a.Store.Exec(r.Context(), `INSERT INTO app_config(key, value, updated_at) VALUES ($1,$2,now())
		ON CONFLICT (key) DO UPDATE SET value=EXCLUDED.value, updated_at=now()`, aiGenerationKey, value)
	if err != nil {
		return err
	}
	a.Store.audit(r.Context(), act.id, "update", "ai_generation", aiGenerationKey, value)
	writeOK(w, map[string]any{"enabled": *req.Enabled})
	return nil
}

var blockedPhrases = []struct{ phrase, reason string }{
	{"儿童色情", "违法色情"},
	{"制作冰毒", "毒品"},
	{"制造炸药", "爆炸物"},
	{"恐怖袭击教程", "暴恐"},
}

const contentRefusal = "这个问题无法继续解读，请换一个问法。"

func inspectionBlocked(err error) bool {
	if err == nil {
		return false
	}
	s := strings.ToLower(err.Error())
	return strings.Contains(s, "data_inspection_failed") || strings.Contains(s, "datainspectionfailed")
}

func modelOutcome(err error) (audit, status, msg string) {
	if err == nil {
		return "通过", "success", ""
	}
	if inspectionBlocked(err) {
		return "拦截:百炼安全护栏", "blocked", err.Error()
	}
	return "通过", "fail", err.Error()
}

func contentBlockReason(text string) string {
	folded := strings.ToLower(text)
	for _, item := range blockedPhrases {
		if strings.Contains(folded, strings.ToLower(item.phrase)) {
			return item.reason
		}
	}
	return ""
}

func promptTexts(task string, vars map[string]any) (user, full string) {
	if vars == nil {
		vars = map[string]any{}
	}
	user, _ = vars["question"].(string)
	sys, _ := vars["system"].(string)
	if strings.TrimSpace(sys) == "" {
		sys = readingflow.DefaultSystem(task)
	}
	return user, "SYSTEM:\n" + sys + "\nUSER:\n" + user
}

type traceRT struct {
	base http.RoundTripper
}

func (t traceRT) RoundTrip(req *http.Request) (*http.Response, error) {
	base := t.base
	if base == nil {
		base = http.DefaultTransport
	}
	if id := traceFrom(req.Context()); id != "" && req.Header.Get("X-Trace-Id") == "" {
		req.Header.Set("X-Trace-Id", id)
	}
	res, err := base.RoundTrip(req)
	if res != nil {
		if box := llmBoxFrom(req.Context()); box != nil {
			for _, h := range []string{"X-Request-Id", "X-Dashscope-Request-Id", "Request-Id"} {
				if v := strings.TrimSpace(res.Header.Get(h)); v != "" {
					box.set(v)
					break
				}
			}
		}
	}
	return res, err
}

func wrapTraceTransport(base http.RoundTripper) http.RoundTripper {
	if _, ok := base.(traceRT); ok {
		return base
	}
	return traceRT{base: base}
}

func (a *App) writeModelLog(ctx context.Context, task, user, prompt, reply, auditResult, status, errMsg, vendor, model, llmID string, started time.Time) {
	if a == nil || a.Store == nil {
		return
	}
	if len(errMsg) > 4000 {
		errMsg = errMsg[:4000]
	}
	bill, _ := ctx.Value(aiBillKey{}).(aiBill)
	if bill.Kind == "time_letter" {
		user = "时光来信"
		prompt = "时光来信"
		if reply != "" {
			reply = "时光来信"
		}
	}
	traceID := traceFrom(ctx)
	ip := ipFrom(ctx)
	dbCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_, err := a.Store.Exec(dbCtx, `INSERT INTO ai_call_logs(
		trace_id, llm_request_id, client_ip, user_id, reading_id, job_id, task, vendor_name, model_name,
		user_query, prompt, model_reply, content_audit, status, error_text, cost_ms)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16)`,
		traceID, llmID, ip, nullIfZero(bill.UserID), nullIfZero(bill.ReadingID), nullIfZero(bill.JobID),
		task, vendor, model, user, prompt, reply, auditResult, status, errMsg, int(time.Since(started).Milliseconds()))
	if err != nil {
		log.Printf("ai call log: %v", err)
	}
}

// rejectModel 在真正调用供应商之前拦住关闭开关和明显违规文本。拦住的请求同样落审计。
func (a *App) rejectModel(ctx context.Context, task, user, full string, started time.Time) error {
	if !a.aiGenerationEnabled(ctx) {
		a.writeModelLog(ctx, task, user, full, "", "关闭", "disabled", "解读暂时关闭", "", "", "", started)
		return biz("解读暂时关闭")
	}
	if reason := contentBlockReason(user); reason != "" {
		a.writeModelLog(ctx, task, user, full, "", "拦截:"+reason, "blocked", reason, "", "", "", started)
		return bizCode("content_blocked", "内容未通过审核")
	}
	return nil
}
