package cmd

import (
	"context"
	"errors"
	"os"
	"strings"

	"github.com/gogf/gf/v2/frame/g"
	"github.com/gogf/gf/v2/os/gcmd"

	"tata/server/internal/tata"
)

const (
	jwtSecretEnv = "TATA_JWT_SECRET"
	// legacyJWTSecret 是曾经写死在代码里的签名密钥，已公开，禁止再使用。
	legacyJWTSecret = "tata-demo-jwt-secret-change-me"
	minJWTSecretLen = 32
)

// loadJWTSecret 读取访问令牌的 HS256 签名密钥。环境变量优先，其次是配置文件 jwt.secret。
// 没有可用密钥时返回错误，服务拒绝启动。
func loadJWTSecret(fromConfig string) ([]byte, error) {
	secret := strings.TrimSpace(os.Getenv(jwtSecretEnv))
	if secret == "" {
		secret = strings.TrimSpace(fromConfig)
	}
	switch {
	case secret == "":
		return nil, errors.New("缺少 JWT 签名密钥：请设置环境变量 " + jwtSecretEnv + " 或配置 jwt.secret（可用 openssl rand -hex 32 生成）")
	case secret == legacyJWTSecret:
		return nil, errors.New("JWT 签名密钥不能使用已公开的旧密钥，请重新生成")
	case len(secret) < minJWTSecretLen:
		return nil, errors.New("JWT 签名密钥至少需要 32 字节（可用 openssl rand -hex 32 生成）")
	}
	return []byte(secret), nil
}

var Main = gcmd.Command{
	Name:  "tata",
	Usage: "tata",
	Brief: "塔塔后端，GoFrame + Eino",
	Func: func(ctx context.Context, parser *gcmd.Parser) (err error) {
		jwtSecret, err := loadJWTSecret(g.Cfg().MustGet(ctx, "jwt.secret").String())
		if err != nil {
			return err
		}
		store, err := tata.Open(ctx, "", []byte("0123456789abcdef0123456789abcdef"))
		if err != nil {
			return err
		}
		app := &tata.App{Store: store, JWTSecret: jwtSecret}
		signSecret := strings.TrimSpace(g.Cfg().MustGet(ctx, "upload.cardSignSecret").String())
		if signSecret == "" {
			signSecret = string(app.JWTSecret)
		}
		signTTL := g.Cfg().MustGet(ctx, "upload.cardSignTTL").Duration()
		tata.SetCardAssetSigner([]byte(signSecret), signTTL)
		app.InviteRewardAmount = g.Cfg().MustGet(ctx, "invite.rewardAmount").Int()
		if app.InviteRewardAmount <= 0 {
			app.InviteRewardAmount = tata.DefaultInviteRewardAmount
		}
		app.InviteMaxPeople = g.Cfg().MustGet(ctx, "invite.maxPeople").Int()
		if app.InviteMaxPeople <= 0 {
			app.InviteMaxPeople = tata.DefaultInviteMaxPeople
		}
		g.Log().Infof(ctx, "invite reward amount=%d max people=%d", app.InviteRewardAmount, app.InviteMaxPeople)
		encSeeds, encErr := tata.ParseEncSeeds(g.Cfg().MustGet(ctx, "appEnc.keys").MapStrStr())
		if encErr != nil {
			g.Log().Warningf(ctx, "appEnc keys: %v", encErr)
		}
		app.Enc = &tata.EncConfig{
			Enabled:        g.Cfg().MustGet(ctx, "appEnc.enabled").Bool(),
			AllowPlaintext: g.Cfg().MustGet(ctx, "appEnc.allowPlaintext").Bool(),
			DefaultKeyVer:  g.Cfg().MustGet(ctx, "appEnc.defaultKeyVer").Int(),
			Seeds:          encSeeds,
		}
		if app.Enc.DefaultKeyVer <= 0 {
			app.Enc.DefaultKeyVer = 1
		}
		if app.Enc.Enabled && app.Enc.HasAnyKey() {
			g.Log().Infof(ctx, "appEnc enabled allowPlaintext=%v keys=%d", app.Enc.AllowPlaintext, len(app.Enc.Seeds))
		} else if app.Enc.Enabled {
			g.Log().Warning(ctx, "appEnc enabled but no valid keys; encryption inactive")
			app.Enc.Enabled = false
		}
		tata.SetAssetPublicBase(g.Cfg().MustGet(ctx, "upload.publicBaseUrl").String())
		app.Upload = tata.NewUploader(tata.UploadConfig{
			Driver:      g.Cfg().MustGet(ctx, "upload.driver").String(),
			LocalDir:    g.Cfg().MustGet(ctx, "upload.localDir").String(),
			AccelPrefix: g.Cfg().MustGet(ctx, "upload.accelPrefix").String(),
			OSS: tata.OSSConfig{
				Endpoint:        g.Cfg().MustGet(ctx, "upload.oss.endpoint").String(),
				Bucket:          g.Cfg().MustGet(ctx, "upload.oss.bucket").String(),
				AccessKeyId:     g.Cfg().MustGet(ctx, "upload.oss.accessKeyId").String(),
				AccessKeySecret: g.Cfg().MustGet(ctx, "upload.oss.accessKeySecret").String(),
				Prefix:          g.Cfg().MustGet(ctx, "upload.oss.prefix").String(),
				PublicBaseURL:   g.Cfg().MustGet(ctx, "upload.oss.publicBaseUrl").String(),
			},
		})
		switch app.Upload.Driver() {
		case "oss":
			if app.Upload.OSSReady() {
				g.Log().Info(ctx, "upload driver oss")
			} else {
				g.Log().Warning(ctx, "upload driver oss but unconfigured")
			}
		default:
			g.Log().Info(ctx, "upload driver local")
		}
		app.Mail = tata.NewSMTPMailer(tata.MailConfig{
			Enabled:  g.Cfg().MustGet(ctx, "mail.enabled").Bool(),
			Host:     g.Cfg().MustGet(ctx, "mail.host").String(),
			Port:     g.Cfg().MustGet(ctx, "mail.port").Int(),
			Username: g.Cfg().MustGet(ctx, "mail.username").String(),
			Password: g.Cfg().MustGet(ctx, "mail.password").String(),
			From:     g.Cfg().MustGet(ctx, "mail.from").String(),
			FromName: g.Cfg().MustGet(ctx, "mail.fromName").String(),
		})
		if app.Mail.Ready() {
			g.Log().Info(ctx, "mail smtp enabled")
		} else {
			g.Log().Info(ctx, "mail smtp disabled (unconfigured); email codes will not send")
		}
		tata.SetReviewAccount(tata.ReviewAccount{
			Enabled: g.Cfg().MustGet(ctx, "review.enabled").Bool(),
			Email:   g.Cfg().MustGet(ctx, "review.email").String(),
			Code:    g.Cfg().MustGet(ctx, "review.code").String(),
		})
		if err = store.EnsureReviewUser(ctx); err != nil {
			return err
		}
		if g.Cfg().MustGet(ctx, "review.enabled").Bool() {
			g.Log().Infof(ctx, "review account enabled email=%s", strings.ToLower(strings.TrimSpace(g.Cfg().MustGet(ctx, "review.email").String())))
		} else {
			g.Log().Info(ctx, "review account disabled")
		}
		app.WeChat = tata.NewWeChatClient(tata.WeChatConfig{
			Enabled:   g.Cfg().MustGet(ctx, "wechat.enabled").Bool(),
			AppID:     g.Cfg().MustGet(ctx, "wechat.appId").String(),
			AppSecret: g.Cfg().MustGet(ctx, "wechat.appSecret").String(),
		})
		if app.WeChat.Ready() {
			g.Log().Info(ctx, "wechat login enabled")
		} else {
			g.Log().Info(ctx, "wechat login disabled (unconfigured)")
		}
		app.Apple = tata.NewAppleVerifier(tata.AppleConfig{
			Enabled:    g.Cfg().MustGet(ctx, "apple.enabled").Bool(),
			ClientID:   g.Cfg().MustGet(ctx, "apple.clientId").String(),
			TeamID:     g.Cfg().MustGet(ctx, "apple.teamId").String(),
			KeyID:      g.Cfg().MustGet(ctx, "apple.keyId").String(),
			PrivateKey: g.Cfg().MustGet(ctx, "apple.privateKey").String(),
		})
		if app.Apple.Ready() {
			g.Log().Info(ctx, "apple login enabled")
		} else {
			g.Log().Info(ctx, "apple login disabled (unconfigured)")
		}
		app.AppleStore = tata.NewAppleStoreClient(tata.AppleIAPConfig{
			Enabled:                g.Cfg().MustGet(ctx, "apple.iap.enabled").Bool(),
			IssuerID:               g.Cfg().MustGet(ctx, "apple.iap.issuerId").String(),
			KeyID:                  g.Cfg().MustGet(ctx, "apple.iap.keyId").String(),
			PrivateKey:             g.Cfg().MustGet(ctx, "apple.iap.privateKey").String(),
			BundleID:               g.Cfg().MustGet(ctx, "apple.iap.bundleId").String(),
			SharedSecret:           g.Cfg().MustGet(ctx, "apple.iap.sharedSecret").String(),
			ExcludeOldTransactions: g.Cfg().MustGet(ctx, "apple.iap.excludeOldTransactions").Bool(),
			RealVerify:             g.Cfg().MustGet(ctx, "apple.iap.realVerify").Bool(),
			PreferSandbox:          g.Cfg().MustGet(ctx, "apple.iap.preferSandbox").Bool(),
		})
		if app.AppleStore.Ready() {
			if app.AppleStore.RealVerifyEnabled() {
				g.Log().Info(ctx, "apple iap real verify enabled")
			} else {
				g.Log().Info(ctx, "apple iap credentials present but realVerify=false (local mapping)")
			}
		} else {
			g.Log().Info(ctx, "apple iap server api disabled (unconfigured); local mapping only")
		}
		app.Alipay = tata.NewAlipayClient(tata.AlipayConfig{
			Enabled:                     g.Cfg().MustGet(ctx, "alipay.enabled").Bool(),
			AppID:                       g.Cfg().MustGet(ctx, "alipay.appId").String(),
			PrivateKey:                  g.Cfg().MustGet(ctx, "alipay.privateKey").String(),
			AlipayPublicKey:             g.Cfg().MustGet(ctx, "alipay.alipayPublicKey").String(),
			NotifyURL:                   g.Cfg().MustGet(ctx, "alipay.notifyUrl").String(),
			Gateway:                     g.Cfg().MustGet(ctx, "alipay.gateway").String(),
			SignType:                    g.Cfg().MustGet(ctx, "alipay.signType").String(),
			SellerID:                    g.Cfg().MustGet(ctx, "alipay.sellerId").String(),
			TimeoutExpress:              g.Cfg().MustGet(ctx, "alipay.timeoutExpress").String(),
			CyclePayProductCode:         g.Cfg().MustGet(ctx, "alipay.cyclePayProductCode").String(),
			CyclePayPersonalProductCode: g.Cfg().MustGet(ctx, "alipay.cyclePayPersonalProductCode").String(),
			CyclePaySignScene:           g.Cfg().MustGet(ctx, "alipay.cyclePaySignScene").String(),
		})
		if app.Alipay.Ready() {
			g.Log().Info(ctx, "alipay app pay enabled")
		} else {
			g.Log().Info(ctx, "alipay disabled (unconfigured)")
		}
		app.Push = tata.NewPusher(tata.PushConfig{
			AppID:        g.Cfg().MustGet(ctx, "getui.appId").String(),
			AppKey:       g.Cfg().MustGet(ctx, "getui.appKey").String(),
			AppSecret:    g.Cfg().MustGet(ctx, "getui.appSecret").String(),
			MasterSecret: g.Cfg().MustGet(ctx, "getui.masterSecret").String(),
			BaseURL:      g.Cfg().MustGet(ctx, "getui.baseUrl").String(),
			Enabled:      g.Cfg().MustGet(ctx, "getui.enabled").Bool(),
		})
		if app.Push.Ready() {
			g.Log().Info(ctx, "getui push enabled")
		} else {
			g.Log().Info(ctx, "getui push disabled (unconfigured); only in-app messages stored")
		}
		if _, err = g.Redis().Do(ctx, "PING"); err != nil {
			g.Log().Warningf(ctx, "redis unavailable, email codes and login sessions are disabled: %v", err)
		} else {
			r := tata.RedisFromFrame()
			app.Redis = r
			app.KV = r
			g.Log().Info(ctx, "redis lock enabled")
		}
		go func() {
			n, berr := app.BackfillRegisterRegions(context.Background())
			if berr != nil {
				g.Log().Warningf(ctx, "region backfill: %v", berr)
				return
			}
			g.Log().Infof(ctx, "region backfill resolved %d", n)
		}()
		go func() {
			n, berr := app.ResumeYearlyJobs(context.Background())
			if berr != nil {
				g.Log().Warningf(ctx, "yearly job resume: %v", berr)
				return
			}
			if n > 0 {
				g.Log().Infof(ctx, "resumed %d yearly jobs", n)
			}
		}()
		s := g.Server()
		app.Bind(s)
		g.Log().Info(ctx, "admin http://127.0.0.1:8080/admin  vben http://127.0.0.1:5666/")
		s.Run()
		return nil
	},
}
