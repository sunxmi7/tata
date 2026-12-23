package tata

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strings"
)

const appLaunchedKey = "app.launched"

func parseAppLaunched(raw string) bool {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "true", "1", "on":
		return true
	default:
		return false
	}
}

func (a *App) appLaunched(ctx context.Context) (bool, error) {
	var value string
	err := a.Store.QueryRow(ctx, `SELECT value FROM app_config WHERE key=$1`, appLaunchedKey).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return parseAppLaunched(value), nil
}

func appLaunchView(launched bool) map[string]any {
	return map[string]any{"launched": launched}
}

func (a *App) appLaunch(w http.ResponseWriter, r *http.Request) error {
	launched, err := a.appLaunched(r.Context())
	if err != nil {
		return err
	}
	writeOK(w, appLaunchView(launched))
	return nil
}

func (a *App) adminGetAppLaunch(w http.ResponseWriter, r *http.Request) error {
	act, err := a.adminActor(r, false)
	if err != nil {
		return err
	}
	launched, err := a.appLaunched(r.Context())
	if err != nil {
		return err
	}
	view := appLaunchView(launched)
	view["can_write"] = a.operatorCanWriteModule(r.Context(), act, adminModuleContent)
	writeOK(w, view)
	return nil
}

func (a *App) adminPutAppLaunch(w http.ResponseWriter, r *http.Request) error {
	act, err := a.adminActor(r, true)
	if err != nil {
		return err
	}
	var req struct {
		Launched *bool `json:"launched"`
	}
	if err := decode(r, &req); err != nil {
		return err
	}
	if req.Launched == nil {
		return biz("请设置是否已上线")
	}
	stored := "false"
	if *req.Launched {
		stored = "true"
	}
	if err := a.Store.putConfig(r.Context(), appLaunchedKey, stored); err != nil {
		return err
	}
	a.Store.audit(r.Context(), act.id, "update", "app_launch", "1", stored)
	view := appLaunchView(*req.Launched)
	view["can_write"] = true
	writeOK(w, view)
	return nil
}
