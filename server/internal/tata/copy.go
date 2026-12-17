package tata

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const thumbnailTemplateKey = "card.thumbnail_template"

var yearlySectionDefs = []struct{ key, title string }{
	{"theme", "年度主题"},
	{"domain", "领域启示"},
	{"rhythm", "节奏变化"},
	{"action", "行动建议"},
}

func copyStatus(body string) string {
	if strings.TrimSpace(body) == "" || strings.TrimSpace(body) == helpBodyPending {
		return "pending"
	}
	return "ready"
}

func yearlyConfigKey(year int, section string) string {
	return "yearly." + strconv.Itoa(year) + "." + section
}

func cardYiKey(name string) string {
	return "card." + name + ".yi"
}

func cardThumbnailKey(name string) string {
	return "card." + name + ".thumbnail"
}

func nullableConfig(v string) any {
	v = strings.TrimSpace(v)
	if v == "" {
		return nil
	}
	return v
}

func defaultCardThumbnail(cfg map[string]string) string {
	if v := strings.TrimSpace(cfg[thumbnailDefaultKey]); v != "" {
		return v
	}
	return defaultCardThumbnailPath
}

func resolveCardThumbnail(cfg map[string]string, name string) any {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil
	}
	if v := strings.TrimSpace(cfg[cardThumbnailKey(name)]); v != "" {
		return v
	}
	tpl := strings.TrimSpace(cfg[thumbnailTemplateKey])
	if tpl != "" {
		if card, ok := cardByName(name); ok {
			out := strings.ReplaceAll(tpl, "{id}", strconv.Itoa(card.ID))
			out = strings.ReplaceAll(out, "{name}", url.PathEscape(name))
			if strings.TrimSpace(out) != "" {
				return out
			}
		}
	}
	return defaultCardThumbnail(cfg)
}

func (s *Store) putConfig(ctx context.Context, key, value string) error {
	_, err := s.Exec(ctx, `INSERT INTO app_config(key, value, updated_at) VALUES ($1,$2,now())
		ON CONFLICT (key) DO UPDATE SET value=EXCLUDED.value, updated_at=now()`, key, strings.TrimSpace(value))
	return err
}

func (s *Store) configMap(ctx context.Context, prefix string) (map[string]string, error) {
	rows, err := s.Query(ctx, `SELECT key, value FROM app_config WHERE key LIKE $1`, prefix+"%")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var key, value string
		if err := rows.Scan(&key, &value); err != nil {
			return nil, err
		}
		out[key] = strings.TrimSpace(value)
	}
	return out, rows.Err()
}

func (a *App) loadYearlySections(ctx context.Context, year int) ([]map[string]any, bool, error) {
	cfg, err := a.Store.configMap(ctx, "yearly."+strconv.Itoa(year)+".")
	if err != nil {
		return nil, false, err
	}
	allReady := true
	out := make([]map[string]any, 0, len(yearlySectionDefs))
	for _, def := range yearlySectionDefs {
		body := cfg[yearlyConfigKey(year, def.key)]
		status := copyStatus(body)
		if status != "ready" {
			allReady = false
			body = ""
		}
		out = append(out, map[string]any{
			"key": def.key, "title": def.title, "body": body, "content_status": status,
		})
	}
	return out, allReady, nil
}

func (a *App) applyCardThumbnails(ctx context.Context, r *http.Request, items ...map[string]any) {
	for _, item := range items {
		if item == nil {
			continue
		}
		deck, _ := item["deck_code"].(string)
		cfg := a.faceConfig(ctx, r, deck)
		name, _ := item["card_name"].(string)
		if name == "" {
			name = firstCardName(item["cards"])
		}
		item["card_thumbnail"] = absoluteAssetAny(r, resolveCardThumbnail(cfg, name))
		ori := firstCardOrientation(item["cards"])
		attachCardThumbnails(r, item, cfg)
		if _, ok := item["yi"]; !ok && knownCardName(name) {
			item["card_message"], item["yi"] = dailyLibraryCopy(cfg, name, ori)
		}
	}
}

// attachCardThumbnails fills every drawn face for history and detail.
// card_thumbnail is only the first card; the list cell reads card_thumbnails
// and cards[].image, same as the calendar day list.
func attachCardThumbnails(r *http.Request, item map[string]any, cfg map[string]string) {
	if item == nil {
		return
	}
	raw := cardsBytes(item["cards"])
	if len(raw) == 0 {
		item["card_thumbnails"] = []any{}
		return
	}
	var rows []map[string]any
	if json.Unmarshal(raw, &rows) != nil {
		item["card_thumbnails"] = []any{}
		return
	}
	thumbs := make([]any, 0, len(rows))
	for _, row := range rows {
		name, _ := row["name"].(string)
		if strings.TrimSpace(name) == "" {
			name, _ = row["card_name"].(string)
		}
		img := absoluteAssetAny(r, resolveCardThumbnail(cfg, name))
		if img != nil {
			row["image"] = img
			thumbs = append(thumbs, img)
		}
	}
	item["cards"] = rows
	item["card_thumbnails"] = thumbs
}

func (a *App) attachDailyHome(ctx context.Context, r *http.Request, item map[string]any, target, drawDate, targetDate string) {
	name := firstCardName(item["cards"])
	deck, _ := item["deck_code"].(string)
	cfg := a.faceConfig(ctx, r, deck)
	yi := item["yi"]
	var message any
	thumb := item["card_thumbnail"]
	if knownCardName(name) {
		message, yi = dailyLibraryCopy(cfg, name, firstCardOrientation(item["cards"]))
		thumb = absoluteAssetAny(r, resolveCardThumbnail(cfg, name))
	}
	attachDailyHome(item, target, drawDate, targetDate, yi, message, thumb)
	a.localizeReading(ctx, item)
}

func (a *App) adminGetCopy(w http.ResponseWriter, r *http.Request) error {
	if _, err := a.adminActor(r, false); err != nil {
		return err
	}
	kind := strings.TrimSpace(r.PathValue("kind"))
	switch kind {
	case "yearly":
		year, err := copyYear(r)
		if err != nil {
			return err
		}
		sections, ready, err := a.loadYearlySections(r.Context(), year)
		if err != nil {
			return err
		}
		status := "pending"
		if ready {
			status = "ready"
		}
		writeOK(w, map[string]any{"kind": kind, "year": year, "sections": sections, "content_status": status})
		return nil
	case "cards":
		cfg := a.cardConfig(r.Context())
		list := []map[string]any{}
		for _, card := range deck() {
			list = append(list, map[string]any{
				"card_id":        card.ID,
				"card_name":      card.Name,
				"yi":             nullableConfig(cfg[cardYiKey(card.Name)]),
				"thumbnail":      nullableConfig(cfg[cardThumbnailKey(card.Name)]),
				"card_thumbnail": absoluteAssetAny(r, resolveCardThumbnail(cfg, card.Name)),
			})
		}
		writeOK(w, map[string]any{
			"kind":               kind,
			"thumbnail_template": nullableConfig(cfg[thumbnailTemplateKey]),
			"thumbnail_default":  nullableConfig(cfg[thumbnailDefaultKey]),
			"items":              list,
		})
		return nil
	case "help":
		categories, err := a.helpCopyCategories(r.Context())
		if err != nil {
			return err
		}
		writeOK(w, map[string]any{"kind": kind, "categories": categories})
		return nil
	case "campaigns":
		rows, err := a.Store.Query(r.Context(), `SELECT campaign_id, title, subtitle, badge, detail_title, detail_body, detail_status, status, enabled, sort_order,
			start_at, end_at, COALESCE(image_url,''), placement, jump_type, COALESCE(web_url,''), COALESCE(ios_page,''), COALESCE(android_page,''),
			COALESCE(participation_method,''), COALESCE(participation_condition,''), COALESCE(reward_text,''), COALESCE(validity_text,'')
			FROM campaigns WHERE campaign_id<>'friend_invite' ORDER BY sort_order, campaign_id`)
		if err != nil {
			return err
		}
		defer rows.Close()
		list := []map[string]any{}
		for rows.Next() {
			var id, title, subtitle, badge, detailTitle, detailBody, detailStatus, status, imageURL string
			var placement, jumpType, webURL, iosPage, androidPage, method, condition, rewardText, validityText string
			var enabled bool
			var order int
			var startAt, endAt sql.NullTime
			if err := rows.Scan(&id, &title, &subtitle, &badge, &detailTitle, &detailBody, &detailStatus, &status, &enabled, &order, &startAt, &endAt, &imageURL, &placement, &jumpType, &webURL, &iosPage, &androidPage, &method, &condition, &rewardText, &validityText); err != nil {
				return err
			}
			list = append(list, map[string]any{
				"campaign_id": id, "title": title, "subtitle": subtitle, "badge": badge,
				"detail_title": detailTitle, "detail_body": detailBody, "detail_status": detailStatus,
				"status": status, "enabled": enabled, "sort_order": order,
				"start_at": nullTime(startAt), "end_at": nullTime(endAt),
				"image_url":               emptyAsNil(absoluteAssetURL(r, imageURL)),
				"placement":               placement,
				"jump_type":               jumpType,
				"web_url":                 webURL,
				"ios_page":                iosPage,
				"android_page":            androidPage,
				"participation_method":    method,
				"participation_condition": condition,
				"reward_text":             rewardText,
				"validity_text":           validityText,
			})
		}
		if err := rows.Err(); err != nil {
			return err
		}
		writeOK(w, map[string]any{"kind": kind, "items": list})
		return nil
	case "decks":
		list, err := a.adminDeckItems(r)
		if err != nil {
			return err
		}
		writeOK(w, map[string]any{"kind": kind, "items": list})
		return nil
	case "legal":
		return a.copyLegal(w, r)
	case "contact":
		return a.copyContact(w, r)
	default:
		return biz("文案类型不正确")
	}
}

func (a *App) adminPutCopy(w http.ResponseWriter, r *http.Request) error {
	act, err := a.adminActor(r, true)
	if err != nil {
		return err
	}
	kind := strings.TrimSpace(r.PathValue("kind"))
	switch kind {
	case "yearly":
		var req struct {
			Year     int `json:"year"`
			Sections []struct {
				Key  string `json:"key"`
				Body string `json:"body"`
			} `json:"sections"`
		}
		if err := decode(r, &req); err != nil {
			return err
		}
		if req.Year < 2000 || req.Year > 2100 {
			return biz("年份不正确")
		}
		allowed := map[string]bool{}
		for _, def := range yearlySectionDefs {
			allowed[def.key] = true
		}
		if len(req.Sections) == 0 {
			return biz("请填写年运段落")
		}
		for _, sec := range req.Sections {
			if !allowed[sec.Key] {
				return biz("年运段落不正确")
			}
			if err := a.Store.putConfig(r.Context(), yearlyConfigKey(req.Year, sec.Key), sec.Body); err != nil {
				return err
			}
		}
		a.Store.audit(r.Context(), act.id, "update", "copy", kind, strconv.Itoa(req.Year))
		sections, ready, err := a.loadYearlySections(r.Context(), req.Year)
		if err != nil {
			return err
		}
		status := "pending"
		if ready {
			status = "ready"
		}
		writeOK(w, map[string]any{"kind": kind, "year": req.Year, "sections": sections, "content_status": status})
		return nil
	case "cards":
		var req struct {
			CardName          string  `json:"card_name"`
			Yi                *string `json:"yi"`
			Thumbnail         *string `json:"thumbnail"`
			ThumbnailTemplate *string `json:"thumbnail_template"`
			ThumbnailDefault  *string `json:"thumbnail_default"`
		}
		if err := decode(r, &req); err != nil {
			return err
		}
		if req.ThumbnailTemplate != nil {
			if err := a.Store.putConfig(r.Context(), thumbnailTemplateKey, *req.ThumbnailTemplate); err != nil {
				return err
			}
		}
		if req.ThumbnailDefault != nil {
			if err := a.Store.putConfig(r.Context(), thumbnailDefaultKey, *req.ThumbnailDefault); err != nil {
				return err
			}
		}
		name := strings.TrimSpace(req.CardName)
		if name == "" {
			if req.ThumbnailTemplate == nil && req.ThumbnailDefault == nil {
				return biz("牌名不正确")
			}
			a.Store.audit(r.Context(), act.id, "update", "copy", kind, "card_assets")
			break
		}
		if !knownCardName(name) {
			return biz("牌名不正确")
		}
		if req.Yi != nil || req.Thumbnail != nil {
			if err := a.Store.patchCardAssets(r.Context(), name, req.Yi, req.Thumbnail); err != nil {
				return err
			}
		}
		a.Store.audit(r.Context(), act.id, "update", "copy", kind, name)
	case "help":
		if err := a.putCopyHelp(r, act.id); err != nil {
			return err
		}
	case "campaigns":
		var req struct {
			CampaignID             string  `json:"campaign_id"`
			Title                  string  `json:"title"`
			Subtitle               string  `json:"subtitle"`
			Badge                  string  `json:"badge"`
			DetailTitle            string  `json:"detail_title"`
			DetailBody             string  `json:"detail_body"`
			Status                 string  `json:"status"`
			Enabled                *bool   `json:"enabled"`
			StartAt                *string `json:"start_at"`
			EndAt                  *string `json:"end_at"`
			ImageURL               *string `json:"image_url"`
			Placement              *string `json:"placement"`
			JumpType               *string `json:"jump_type"`
			WebURL                 *string `json:"web_url"`
			IOSPage                *string `json:"ios_page"`
			AndroidPage            *string `json:"android_page"`
			ParticipationMethod    *string `json:"participation_method"`
			ParticipationCondition *string `json:"participation_condition"`
			RewardText             *string `json:"reward_text"`
			ValidityText           *string `json:"validity_text"`
		}
		if err := decode(r, &req); err != nil {
			return err
		}
		if req.CampaignID == "friend_invite" || !validContentID(req.CampaignID) {
			return biz("活动不存在")
		}
		var curTitle, curSub, curBadge, curDetailTitle, curDetailBody, curStatus, curImage string
		var curPlacement, curJump, curWeb, curIOSPage, curAndroidPage, curMethod, curCondition, curReward, curValidity string
		var curEnabled bool
		var curStart, curEnd sql.NullTime
		err := a.Store.QueryRow(r.Context(), `SELECT title, subtitle, badge, detail_title, detail_body, status, enabled, start_at, end_at, COALESCE(image_url,''),
			placement, jump_type, COALESCE(web_url,''), COALESCE(ios_page,''), COALESCE(android_page,''),
			COALESCE(participation_method,''), COALESCE(participation_condition,''), COALESCE(reward_text,''), COALESCE(validity_text,'')
			FROM campaigns WHERE campaign_id=$1`, req.CampaignID).Scan(&curTitle, &curSub, &curBadge, &curDetailTitle, &curDetailBody, &curStatus, &curEnabled, &curStart, &curEnd, &curImage, &curPlacement, &curJump, &curWeb, &curIOSPage, &curAndroidPage, &curMethod, &curCondition, &curReward, &curValidity)
		if errors.Is(err, sql.ErrNoRows) {
			return biz("活动不存在")
		}
		if err != nil {
			return err
		}
		title := strings.TrimSpace(req.Title)
		if title == "" {
			title = curTitle
		}
		subtitle := req.Subtitle
		if subtitle == "" {
			subtitle = curSub
		}
		badge := req.Badge
		if badge == "" {
			badge = curBadge
		}
		detailTitle := strings.TrimSpace(req.DetailTitle)
		if detailTitle == "" {
			detailTitle = curDetailTitle
		}
		detailBody := strings.TrimSpace(req.DetailBody)
		if req.DetailBody == "" {
			detailBody = curDetailBody
		}
		status := strings.TrimSpace(req.Status)
		if status == "" {
			status = curStatus
		}
		if status != "ongoing" && status != "ended" {
			return biz("活动状态不正确")
		}
		enabled := curEnabled
		if req.Enabled != nil {
			enabled = *req.Enabled
		}
		startAt := nullTime(curStart)
		endAt := nullTime(curEnd)
		if req.StartAt != nil {
			t, perr := parseCampaignTimePtr(req.StartAt)
			if perr != nil {
				return perr
			}
			startAt = t
		}
		if req.EndAt != nil {
			t, perr := parseCampaignTimePtr(req.EndAt)
			if perr != nil {
				return perr
			}
			endAt = t
		}
		imageURL := curImage
		if req.ImageURL != nil {
			imageURL = strings.TrimSpace(*req.ImageURL)
			if err := optionalAssetURL(imageURL); err != nil {
				return err
			}
		}
		placement := curPlacement
		if req.Placement != nil {
			placement, err = normalizePlacement(*req.Placement)
			if err != nil {
				return err
			}
		}
		if placement == "participation_slot" {
			var other string
			err = a.Store.QueryRow(r.Context(), `SELECT campaign_id FROM campaigns WHERE placement='participation_slot' AND campaign_id<>$1`, req.CampaignID).Scan(&other)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return err
			}
			if err == nil {
				return biz("参与活动位已有活动")
			}
		}
		jumpType, webURL, iosPage, androidPage := curJump, curWeb, curIOSPage, curAndroidPage
		if req.JumpType != nil {
			jumpType = *req.JumpType
		}
		if req.WebURL != nil {
			webURL = *req.WebURL
		}
		if req.IOSPage != nil {
			iosPage = *req.IOSPage
		}
		if req.AndroidPage != nil {
			androidPage = *req.AndroidPage
		}
		jump, jerr := normalizeCampaignJump(jumpType, webURL, iosPage, androidPage)
		if jerr != nil {
			return jerr
		}
		method, condition, rewardText, validityText := curMethod, curCondition, curReward, curValidity
		if req.ParticipationMethod != nil {
			method, err = optionalCampaignCopy(*req.ParticipationMethod)
			if err != nil {
				return err
			}
		}
		if req.ParticipationCondition != nil {
			condition, err = optionalCampaignCopy(*req.ParticipationCondition)
			if err != nil {
				return err
			}
		}
		if req.RewardText != nil {
			rewardText, err = optionalCampaignCopy(*req.RewardText)
			if err != nil {
				return err
			}
		}
		if req.ValidityText != nil {
			validityText, err = optionalCampaignCopy(*req.ValidityText)
			if err != nil {
				return err
			}
		}
		detailStatus := copyStatus(detailBody)
		if _, err := a.Store.Exec(r.Context(), `UPDATE campaigns SET title=$1, subtitle=$2, badge=$3, detail_title=$4, detail_body=$5, detail_status=$6, status=$7, enabled=$8,
			start_at=$9, end_at=$10, image_url=$11, placement=$12, jump_type=$13, web_url=$14, ios_page=$15, android_page=$16,
			participation_method=$17, participation_condition=$18, reward_text=$19, validity_text=$20
			WHERE campaign_id=$21`,
			title, subtitle, badge, detailTitle, detailBody, detailStatus, status, enabled, startAt, endAt, imageURL,
			placement, jump.jumpType, jump.webURL, jump.iosPage, jump.androidPage, method, condition, rewardText, validityText, req.CampaignID); err != nil {
			return err
		}
		a.Store.audit(r.Context(), act.id, "update", "copy", kind, req.CampaignID)
	case "decks":
		var req struct {
			Code           string       `json:"code"`
			Name           string       `json:"name"`
			Thumbnail      *string      `json:"thumbnail"`
			CoverURL       *string      `json:"cover_url"`
			BackURL        *string      `json:"back_url"`
			Description    *string      `json:"description"`
			Tags           *[]string    `json:"tags"`
			Enabled        *bool        `json:"enabled"`
			UnlockRequired *bool        `json:"unlock_required"`
			SortOrder      *int         `json:"sort_order"`
			Faces          []deckFaceIn `json:"faces"`
		}
		if err := decode(r, &req); err != nil {
			return err
		}
		code := strings.ToLower(strings.TrimSpace(req.Code))
		if !validContentID(code) {
			return biz("牌面编码不正确")
		}
		var curName, curThumb, curBack, curDesc, curTags string
		var curEnabled, curUnlock bool
		var curSort int
		err := a.Store.QueryRow(r.Context(), `SELECT name, thumbnail, back_url, enabled, sort_order, description, tags, unlock_required FROM decks WHERE code=$1`, code).
			Scan(&curName, &curThumb, &curBack, &curEnabled, &curSort, &curDesc, &curTags, &curUnlock)
		exists := err == nil
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		name := strings.TrimSpace(req.Name)
		if name == "" {
			name = curName
		}
		if name == "" {
			return biz("请填写牌面名称")
		}
		thumb := curThumb
		if req.CoverURL != nil {
			thumb = strings.TrimSpace(*req.CoverURL)
		} else if req.Thumbnail != nil {
			thumb = strings.TrimSpace(*req.Thumbnail)
		}
		thumb = canonicalStoredAsset(thumb)
		if err := optionalAssetURL(thumb); err != nil {
			return err
		}
		back := curBack
		if req.BackURL != nil {
			back = canonicalStoredAsset(strings.TrimSpace(*req.BackURL))
		}
		if err := optionalAssetURL(back); err != nil {
			return err
		}
		desc := curDesc
		if req.Description != nil {
			d, nerr := normalizeDeckDescription(*req.Description)
			if nerr != nil {
				return nerr
			}
			desc = d
		}
		tagJSON := curTags
		if req.Tags != nil {
			tags, nerr := normalizeDeckTags(*req.Tags)
			if nerr != nil {
				return nerr
			}
			tagJSON = encodeDeckTags(tags)
		}
		enabled := true
		if exists {
			enabled = curEnabled
		}
		if req.Enabled != nil {
			enabled = *req.Enabled
		}
		sortOrder := curSort
		if req.SortOrder != nil {
			sortOrder = *req.SortOrder
		}
		unlockRequired := false
		if exists {
			unlockRequired = curUnlock
		}
		if req.UnlockRequired != nil {
			unlockRequired = *req.UnlockRequired
		}
		if !enabled {
			var n int
			if err := a.Store.QueryRow(r.Context(), `SELECT count(*) FROM decks WHERE enabled=true AND code<>$1`, code).Scan(&n); err != nil {
				return err
			}
			if n == 0 {
				return biz("至少保留一套启用的牌面风格")
			}
		}
		if exists {
			if _, err := a.Store.Exec(r.Context(), `UPDATE decks SET name=$1, thumbnail=$2, back_url=$3, enabled=$4, sort_order=$5, description=$6, tags=$7, unlock_required=$8, updated_at=now() WHERE code=$9`,
				name, thumb, back, enabled, sortOrder, desc, tagJSON, unlockRequired, code); err != nil {
				return err
			}
		} else {
			if _, err := a.Store.Exec(r.Context(), `INSERT INTO decks(code, name, thumbnail, back_url, enabled, sort_order, description, tags, unlock_required) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)`,
				code, name, thumb, back, enabled, sortOrder, desc, tagJSON, unlockRequired); err != nil {
				return err
			}
		}
		if req.Faces != nil {
			if err := a.Store.replaceDeckFaces(r.Context(), code, req.Faces); err != nil {
				return err
			}
		}
		a.Store.audit(r.Context(), act.id, "update", "copy", kind, code)
	case "contact":
		if err := a.putCopyContact(r, act.id); err != nil {
			return err
		}
	default:
		return biz("文案类型不正确")
	}
	return a.adminGetCopy(w, r)
}

func copyYear(r *http.Request) (int, error) {
	raw := strings.TrimSpace(r.URL.Query().Get("year"))
	if raw == "" {
		return time.Now().In(time.FixedZone("CST", 8*3600)).Year(), nil
	}
	year, err := strconv.Atoi(raw)
	if err != nil || year < 2000 || year > 2100 {
		return 0, biz("年份不正确")
	}
	return year, nil
}

func (a *App) helpCopyCategories(ctx context.Context) ([]map[string]any, error) {
	rows, err := a.Store.Query(ctx, `SELECT c.category_id, c.title, c.sort_order, a.article_id, a.title, a.body, a.body_status, a.sort_order
		FROM help_categories c
		LEFT JOIN help_articles a ON a.category_id = c.category_id
		ORDER BY c.sort_order, c.category_id, a.sort_order, a.article_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	order := []string{}
	byID := map[string]map[string]any{}
	for rows.Next() {
		var categoryID, categoryTitle string
		var categorySort int
		var articleID, title, body, status sql.NullString
		var articleSort sql.NullInt64
		if err := rows.Scan(&categoryID, &categoryTitle, &categorySort, &articleID, &title, &body, &status, &articleSort); err != nil {
			return nil, err
		}
		cat, ok := byID[categoryID]
		if !ok {
			cat = map[string]any{
				"category_id": categoryID, "title": categoryTitle, "sort_order": categorySort,
				"articles": []map[string]any{},
			}
			byID[categoryID] = cat
			order = append(order, categoryID)
		}
		if articleID.Valid {
			articles := cat["articles"].([]map[string]any)
			cat["articles"] = append(articles, map[string]any{
				"article_id": articleID.String, "title": title.String, "body": body.String,
				"body_status": status.String, "sort_order": articleSort.Int64,
			})
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make([]map[string]any, 0, len(order))
	for _, id := range order {
		out = append(out, byID[id])
	}
	return out, nil
}

func (a *App) putCopyHelp(r *http.Request, operatorID int64) error {
	var req struct {
		ArticleID     string `json:"article_id"`
		CategoryID    string `json:"category_id"`
		CategoryTitle string `json:"category_title"`
		Title         string `json:"title"`
		Body          string `json:"body"`
		SortOrder     *int   `json:"sort_order"`
	}
	if err := decode(r, &req); err != nil {
		return err
	}
	if strings.TrimSpace(req.ArticleID) == "" {
		if !validContentID(req.CategoryID) {
			return biz("问题分类不正确")
		}
		title := strings.TrimSpace(req.CategoryTitle)
		if title == "" {
			return biz("请填写分类名称")
		}
		var tag tagResult
		var err error
		if req.SortOrder == nil {
			tag, err = a.Store.Exec(r.Context(), `UPDATE help_categories SET title=$1 WHERE category_id=$2`, title, req.CategoryID)
		} else {
			tag, err = a.Store.Exec(r.Context(), `UPDATE help_categories SET title=$1, sort_order=$2 WHERE category_id=$3`, title, *req.SortOrder, req.CategoryID)
		}
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return biz("问题分类不正确")
		}
		a.Store.audit(r.Context(), operatorID, "update", "copy", "help", req.CategoryID)
		return nil
	}
	if !validContentID(req.ArticleID) {
		return biz("问题不存在")
	}
	if req.CategoryID != "" {
		if !validContentID(req.CategoryID) {
			return biz("问题分类不正确")
		}
		var n int
		if err := a.Store.QueryRow(r.Context(), `SELECT count(*) FROM help_categories WHERE category_id=$1`, req.CategoryID).Scan(&n); err != nil {
			return err
		}
		if n == 0 {
			return biz("问题分类不正确")
		}
	}
	body := strings.TrimSpace(req.Body)
	status := copyStatus(body)
	if status != "ready" {
		body = helpBodyPending
		status = "pending"
	}
	title := strings.TrimSpace(req.Title)
	tag, err := a.Store.Exec(r.Context(), `UPDATE help_articles SET
		title=CASE WHEN $1='' THEN title ELSE $1 END,
		body=$2, body_status=$3,
		category_id=CASE WHEN $4='' THEN category_id ELSE $4 END,
		sort_order=COALESCE($5, sort_order)
		WHERE article_id=$6`,
		title, body, status, req.CategoryID, req.SortOrder, req.ArticleID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return biz("问题不存在")
	}
	a.Store.audit(r.Context(), operatorID, "update", "copy", "help", req.ArticleID)
	return nil
}

func parseCampaignTimePtr(raw *string) (any, error) {
	if raw == nil {
		return nil, nil
	}
	s := strings.TrimSpace(*raw)
	if s == "" {
		return nil, nil
	}
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return nil, biz("活动时间不正确")
	}
	return t, nil
}

func (a *App) adminPostCopy(w http.ResponseWriter, r *http.Request) error {
	act, err := a.adminActor(r, true)
	if err != nil {
		return err
	}
	kind := strings.TrimSpace(r.PathValue("kind"))
	if kind == "campaigns" {
		var req struct {
			CampaignID             string  `json:"campaign_id"`
			Title                  string  `json:"title"`
			Subtitle               string  `json:"subtitle"`
			Badge                  string  `json:"badge"`
			DetailTitle            string  `json:"detail_title"`
			DetailBody             string  `json:"detail_body"`
			Status                 string  `json:"status"`
			Enabled                *bool   `json:"enabled"`
			SortOrder              *int    `json:"sort_order"`
			StartAt                *string `json:"start_at"`
			EndAt                  *string `json:"end_at"`
			ImageURL               string  `json:"image_url"`
			Placement              string  `json:"placement"`
			JumpType               string  `json:"jump_type"`
			WebURL                 string  `json:"web_url"`
			IOSPage                string  `json:"ios_page"`
			AndroidPage            string  `json:"android_page"`
			ParticipationMethod    string  `json:"participation_method"`
			ParticipationCondition string  `json:"participation_condition"`
			RewardText             string  `json:"reward_text"`
			ValidityText           string  `json:"validity_text"`
		}
		if err := decode(r, &req); err != nil {
			return err
		}
		id := strings.TrimSpace(req.CampaignID)
		if id == "friend_invite" || !validContentID(id) {
			return biz("活动编码不正确")
		}
		title := strings.TrimSpace(req.Title)
		if title == "" {
			return biz("请填写活动名称")
		}
		detailTitle := strings.TrimSpace(req.DetailTitle)
		if detailTitle == "" {
			detailTitle = title
		}
		detailBody := strings.TrimSpace(req.DetailBody)
		status := strings.TrimSpace(req.Status)
		if status == "" {
			status = "ongoing"
		}
		if status != "ongoing" && status != "ended" {
			return biz("活动状态不正确")
		}
		enabled := true
		if req.Enabled != nil {
			enabled = *req.Enabled
		}
		sortOrder := 100
		if req.SortOrder != nil {
			sortOrder = *req.SortOrder
		}
		startAt, err := parseCampaignTimePtr(req.StartAt)
		if err != nil {
			return err
		}
		endAt, err := parseCampaignTimePtr(req.EndAt)
		if err != nil {
			return err
		}
		imageURL := strings.TrimSpace(req.ImageURL)
		if err := optionalAssetURL(imageURL); err != nil {
			return err
		}
		placement, err := normalizePlacement(req.Placement)
		if err != nil {
			return err
		}
		if placement == "participation_slot" {
			var other string
			err = a.Store.QueryRow(r.Context(), `SELECT campaign_id FROM campaigns WHERE placement='participation_slot'`).Scan(&other)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return err
			}
			if err == nil {
				return biz("参与活动位已有活动")
			}
		}
		jump, err := normalizeCampaignJump(req.JumpType, req.WebURL, req.IOSPage, req.AndroidPage)
		if err != nil {
			return err
		}
		method, err := optionalCampaignCopy(req.ParticipationMethod)
		if err != nil {
			return err
		}
		condition, err := optionalCampaignCopy(req.ParticipationCondition)
		if err != nil {
			return err
		}
		rewardText, err := optionalCampaignCopy(req.RewardText)
		if err != nil {
			return err
		}
		validityText, err := optionalCampaignCopy(req.ValidityText)
		if err != nil {
			return err
		}
		detailStatus := copyStatus(detailBody)
		if detailStatus != "ready" {
			if detailBody == "" {
				detailBody = "详情页不在本次交付范围。"
			}
			detailStatus = "pending"
		}
		tag, err := a.Store.Exec(r.Context(), `INSERT INTO campaigns(campaign_id, title, subtitle, badge, detail_title, detail_body, detail_status, status, sort_order, enabled, start_at, end_at, image_url, placement, jump_type, web_url, ios_page, android_page, participation_method, participation_condition, reward_text, validity_text)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22)
			ON CONFLICT (campaign_id) DO NOTHING`,
			id, title, req.Subtitle, req.Badge, detailTitle, detailBody, detailStatus, status, sortOrder, enabled, startAt, endAt, imageURL, placement, jump.jumpType, jump.webURL, jump.iosPage, jump.androidPage, method, condition, rewardText, validityText)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return biz("活动已存在")
		}
		a.Store.audit(r.Context(), act.id, "create", "copy", kind, id)
		return a.adminGetCopy(w, r)
	}
	if kind != "help" {
		return biz("文案类型不正确")
	}
	var req struct {
		CategoryID string `json:"category_id"`
		Title      string `json:"title"`
		Body       string `json:"body"`
		SortOrder  *int   `json:"sort_order"`
	}
	if err := decode(r, &req); err != nil {
		return err
	}
	if !validContentID(req.CategoryID) {
		return biz("问题分类不正确")
	}
	var n int
	if err := a.Store.QueryRow(r.Context(), `SELECT count(*) FROM help_categories WHERE category_id=$1`, req.CategoryID).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		return biz("问题分类不正确")
	}
	title := strings.TrimSpace(req.Title)
	if title == "" {
		return biz("请填写问题标题")
	}
	body := strings.TrimSpace(req.Body)
	status := copyStatus(body)
	if status != "ready" {
		body = helpBodyPending
		status = "pending"
	}
	sort := 0
	if req.SortOrder != nil {
		sort = *req.SortOrder
	} else if err := a.Store.QueryRow(r.Context(), `SELECT COALESCE(MAX(sort_order),0)+1 FROM help_articles WHERE category_id=$1`, req.CategoryID).Scan(&sort); err != nil {
		return err
	}
	id, err := newHelpArticleID()
	if err != nil {
		return err
	}
	if _, err := a.Store.Exec(r.Context(), `INSERT INTO help_articles(article_id, category_id, title, body, body_status, sort_order)
		VALUES ($1,$2,$3,$4,$5,$6)`, id, req.CategoryID, title, body, status, sort); err != nil {
		return err
	}
	a.Store.audit(r.Context(), act.id, "create", "copy", "help", id)
	return a.adminGetCopy(w, r)
}

func (a *App) adminDeleteCopy(w http.ResponseWriter, r *http.Request) error {
	act, err := a.adminActor(r, true)
	if err != nil {
		return err
	}
	kind := strings.TrimSpace(r.PathValue("kind"))
	id := strings.TrimSpace(r.PathValue("id"))
	switch kind {
	case "help":
		if !validContentID(id) {
			return biz("问题不存在")
		}
		tag, err := a.Store.Exec(r.Context(), `DELETE FROM help_articles WHERE article_id=$1`, id)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return biz("问题不存在")
		}
		a.Store.audit(r.Context(), act.id, "delete", "copy", "help", id)
	case "campaigns":
		if id == "friend_invite" || !validContentID(id) {
			return biz("活动不存在")
		}
		if _, err := a.Store.Exec(r.Context(), `DELETE FROM banners WHERE campaign_id=$1`, id); err != nil {
			return err
		}
		tag, err := a.Store.Exec(r.Context(), `DELETE FROM campaigns WHERE campaign_id=$1`, id)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return biz("活动不存在")
		}
		a.Store.audit(r.Context(), act.id, "delete", "copy", "campaigns", id)
	default:
		return biz("文案类型不正确")
	}
	return a.adminGetCopy(w, r)
}

func newHelpArticleID() (string, error) {
	buf := make([]byte, 4)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return "q_" + hex.EncodeToString(buf), nil
}
