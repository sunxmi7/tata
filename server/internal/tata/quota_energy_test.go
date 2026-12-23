package tata

import (
	"testing"
)

func TestEnergyLevelBoundaries(t *testing.T) {
	cases := []struct {
		rem, total int
		want       string
	}{
		{150, 150, energyAbundant},
		{91, 150, energyAbundant},
		{90, 150, energySufficient},
		{38, 150, energySufficient},
		{37, 150, energyLow},
		{1, 150, energyLow},
		{0, 150, energyExhausted},
		{0, 0, energyExhausted},
	}
	for _, c := range cases {
		if got := energyLevel(c.rem, c.total); got != c.want {
			t.Fatalf("%d/%d = %s want %s", c.rem, c.total, got, c.want)
		}
	}
	if got := energyLevel(0, nil); got != energyExhausted {
		t.Fatalf("zero remaining with unknown total = %s", got)
	}
	if got := energyLevel(12, nil); got != energySufficient {
		t.Fatalf("positive remaining with unknown total = %s", got)
	}
}

func TestAppQuotaEnergyCardAndPackTotal(t *testing.T) {
	store, ts := newMergeServer(t)
	token, uid := registerUser(t, ts, store, "qenergy")
	setMember(t, store, uid, "month")

	tx, err := store.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, err = creditQuota(t.Context(), tx, uid, 150, nil, "sub-energy", "iap_period_refresh"); err != nil {
		_ = tx.Rollback(t.Context())
		t.Fatal(err)
	}
	if err = tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	assertEnergy(t, listOne(t, ts, token, "/api/app/v1/quota"), energyAbundant, "能量充沛", "full", nil, 0)

	resetMemberLots(t, store, uid, 150, 90)
	assertEnergy(t, listOne(t, ts, token, "/api/app/v1/quota"), energySufficient, "能量充足", "waxing", nil, 0)

	resetMemberLots(t, store, uid, 150, 30)
	assertEnergy(t, listOne(t, ts, token, "/api/app/v1/quota"), energyLow, "能量偏低", "waning", "即将耗尽", 0)

	resetMemberLots(t, store, uid, 150, 0)
	assertEnergy(t, listOne(t, ts, token, "/api/app/v1/quota"), energyExhausted, "本月已耗尽", "new", "额度不足", 0)

	resetMemberLots(t, store, uid, 150, 40)
	tx, err = store.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, err = creditQuota(t.Context(), tx, uid, 20, nil, "pack-a", "iap_quota_pack"); err != nil {
		_ = tx.Rollback(t.Context())
		t.Fatal(err)
	}
	if _, err = creditQuota(t.Context(), tx, uid, 50, nil, "pack-b", "iap_quota_pack"); err != nil {
		_ = tx.Rollback(t.Context())
		t.Fatal(err)
	}
	if err = tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	assertEnergy(t, listOne(t, ts, token, "/api/app/v1/quota"), energySufficient, "能量充足", "waxing", nil, 70)

	var codeID int64
	if err = store.QueryRow(t.Context(), `INSERT INTO redeem_codes(code, kind, amount, benefit_name, sku_code, enabled)
		VALUES ($1,'quota_pack',20,'补充包','pack_quota_20',true) RETURNING id`,
		"ENERGY"+fmtID(uid)).Scan(&codeID); err != nil {
		t.Fatal(err)
	}
	tx, err = store.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	ledgerID, err := creditRedeemQuota(t.Context(), tx, uid, 20, codeID)
	if err != nil {
		_ = tx.Rollback(t.Context())
		t.Fatal(err)
	}
	if _, err = tx.Exec(t.Context(), `INSERT INTO redeem_redemptions(code_id, user_id, quota_ledger_id) VALUES ($1,$2,$3)`,
		codeID, uid, ledgerID); err != nil {
		_ = tx.Rollback(t.Context())
		t.Fatal(err)
	}
	if err = tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	assertEnergy(t, listOne(t, ts, token, "/api/app/v1/quota"), energySufficient, "能量充足", "waxing", nil, 90)

	tx, err = store.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, err = creditQuota(t.Context(), tx, uid, 150, nil, "next-energy", "iap_period_refresh"); err != nil {
		_ = tx.Rollback(t.Context())
		t.Fatal(err)
	}
	if err = tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	assertEnergy(t, listOne(t, ts, token, "/api/app/v1/quota"), energyAbundant, "能量充沛", "full", nil, 0)
}

func assertEnergy(t *testing.T, data map[string]any, level, label, moon string, tag any, pack int) {
	t.Helper()
	if data["energy_level"] != level {
		t.Fatalf("energy_level=%v want %s: %#v", data["energy_level"], level, data)
	}
	if data["energy_label"] != label {
		t.Fatalf("energy_label=%v want %s", data["energy_label"], label)
	}
	if data["energy_moon"] != moon {
		t.Fatalf("energy_moon=%v want %s", data["energy_moon"], moon)
	}
	if tag == nil {
		if data["energy_tag"] != nil {
			t.Fatalf("energy_tag=%v want null", data["energy_tag"])
		}
	} else if data["energy_tag"] != tag {
		t.Fatalf("energy_tag=%v want %v", data["energy_tag"], tag)
	}
	got, ok := data["pack_quota"].(float64)
	if !ok || int(got) != pack {
		t.Fatalf("pack_quota=%v want %d", data["pack_quota"], pack)
	}
}
