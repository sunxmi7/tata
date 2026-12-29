package tata

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"unicode/utf8"

	"golang.org/x/crypto/bcrypt"
)

// legacyOperatorPasswords 是旧版本启动时写入的固定密码，只用来识别并作废这些账号。
var legacyOperatorPasswords = []struct{ username, password string }{
	{"admin", "admin123"},
	{"readonly", "readonly123"},
}

// retiredPasswordHash 不是合法的 bcrypt 哈希，任何密码都无法通过校验。
// 带这个标记的账号不能登录，也不能再启用。
const retiredPasswordHash = "!retired-default-password"

// operatorBootstrapLock 串行化启动时的账号作废和初始管理员创建。
const operatorBootstrapLock = 0x746174616f70

const (
	minBootstrapPasswordLen = 12
	maxBootstrapPasswordLen = 72 // bcrypt 上限
)

// SecureOperators 在对外服务前调用。
// 仍在使用旧固定密码的账号会被停用、作废密码并撤销会话。
// 没有可用管理员且配置了 bootstrapPassword 时，用它创建或恢复 admin。
// 已改过密码的账号不受影响。
func (a *App) SecureOperators(ctx context.Context, bootstrapPassword string) error {
	if bootstrapPassword != "" &&
		(utf8.RuneCountInString(bootstrapPassword) < minBootstrapPasswordLen || len(bootstrapPassword) > maxBootstrapPasswordLen) {
		return fmt.Errorf("admin.bootstrapPassword 长度须为 %d 个字符以上且不超过 %d 字节", minBootstrapPasswordLen, maxBootstrapPasswordLen)
	}
	// 咨询锁绑在一条连接上。缺失的 admin 行锁不住，并发启动时后插入的一方会撞上唯一约束。
	conn, err := a.Store.DB.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, `SELECT pg_advisory_lock($1)`, operatorBootstrapLock); err != nil {
		return err
	}
	defer conn.ExecContext(context.Background(), `SELECT pg_advisory_unlock($1)`, operatorBootstrapLock)

	// 已作废的账号即使被改回启用，也重新停用，旧令牌不能再用。
	if _, err := a.Store.Exec(ctx, `UPDATE operators SET disabled=true WHERE password_hash=$1 AND NOT disabled`, retiredPasswordHash); err != nil {
		return err
	}
	for _, legacy := range legacyOperatorPasswords {
		if err := a.retireLegacyOperator(ctx, legacy.username, legacy.password); err != nil {
			return err
		}
	}

	var active int
	if err := a.Store.QueryRow(ctx, `SELECT count(*) FROM operators WHERE role='admin' AND NOT disabled AND password_hash<>$1`, retiredPasswordHash).Scan(&active); err != nil {
		return err
	}
	if active > 0 {
		return nil
	}
	if bootstrapPassword == "" {
		log.Printf("operators: 没有可用的管理员，请配置 admin.bootstrapPassword 后重启")
		return nil
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(bootstrapPassword), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	// 旧行保持停用，另建一行 admin。访问令牌只认操作员 id，
	// 旧令牌即使没被 Redis 清掉，也会因为旧行已停用而被拒绝。
	tx, err := a.Store.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var oldID int64
	var oldHash, oldRole string
	err = tx.QueryRow(ctx, `SELECT id, password_hash, role FROM operators WHERE username='admin' FOR UPDATE`).Scan(&oldID, &oldHash, &oldRole)
	switch {
	case errors.Is(err, sql.ErrNoRows):
	case err != nil:
		return err
	case oldHash == retiredPasswordHash && oldRole == "admin":
		if _, err := tx.Exec(ctx, `UPDATE operators SET username='retired-admin-' || id::text, disabled=true WHERE id=$1`, oldID); err != nil {
			return err
		}
	default:
		log.Printf("operators: admin 账号已存在且不是旧默认账号，未应用 admin.bootstrapPassword")
		return nil
	}
	if _, err := tx.Exec(ctx, `INSERT INTO operators(username, password_hash, role) VALUES ('admin', $1, 'admin')`, string(hash)); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	log.Printf("operators: 已用 admin.bootstrapPassword 启用 admin 账号")
	return nil
}

func (a *App) retireLegacyOperator(ctx context.Context, username, password string) error {
	var id int64
	var hash string
	err := a.Store.QueryRow(ctx, `SELECT id, password_hash FROM operators WHERE username=$1`, username).Scan(&id, &hash)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if hash == retiredPasswordHash {
		// 上次若在作废后、清会话前中断，这里补清。
		a.dropSessions("admin", id)
		return nil
	}
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) != nil {
		return nil
	}
	tx, err := a.Store.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `UPDATE operators SET password_hash=$1, disabled=true WHERE id=$2 AND password_hash=$3`, retiredPasswordHash, id, hash)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return nil
	}
	if _, err := tx.Exec(ctx, `UPDATE refresh_tokens SET revoked=true WHERE audience='admin' AND subject_id=$1 AND NOT revoked`, id); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	a.dropSessions("admin", id)
	log.Printf("operators: %s 仍在使用旧默认密码，已停用并作废该密码", username)
	return nil
}
