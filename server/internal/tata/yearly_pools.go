package tata

import (
	"crypto/rand"
	"fmt"
	"math/big"
)

// V1.14 splits the 78-card deck into five season pools. Houses still use full_78.
const (
	yearlyPoolFull78      = "full_78"
	yearlyPoolMajor22     = "major_22"
	yearlyPoolWands14     = "wands_14"
	yearlyPoolCups14      = "cups_14"
	yearlyPoolSwords14    = "swords_14"
	yearlyPoolPentacles14 = "pentacles_14"
)

type yearlySeasonPool struct {
	Position     int
	PositionName string
	CardPool     string
	Suit         string
	MinID        int
	MaxID        int
	Hint         string
}

var yearlySeasonPools = []yearlySeasonPool{
	{1, "春", yearlyPoolWands14, "wands", 22, 35, "春只能从权杖牌中抽取"},
	{2, "夏", yearlyPoolCups14, "cups", 36, 49, "夏只能从圣杯牌中抽取"},
	{3, "秋", yearlyPoolSwords14, "swords", 50, 63, "秋只能从宝剑牌中抽取"},
	{4, "冬", yearlyPoolPentacles14, "pentacles", 64, 77, "冬只能从星币牌中抽取"},
	{5, "核心", yearlyPoolMajor22, "", 0, 21, "核心只能从大阿尔卡纳中抽取"},
}

func yearlySeasonPoolByPosition(pos int) (yearlySeasonPool, bool) {
	for _, pool := range yearlySeasonPools {
		if pool.Position == pos {
			return pool, true
		}
	}
	return yearlySeasonPool{}, false
}

func yearlyCardInSeasonPool(pos, cardID int) bool {
	pool, ok := yearlySeasonPoolByPosition(pos)
	return ok && cardID >= pool.MinID && cardID <= pool.MaxID
}

func yearlySeasonPoolIDs(pos int) []int {
	pool, ok := yearlySeasonPoolByPosition(pos)
	if !ok {
		return nil
	}
	out := make([]int, 0, pool.MaxID-pool.MinID+1)
	for id := pool.MinID; id <= pool.MaxID; id++ {
		out = append(out, id)
	}
	return out
}

func yearlySeasonPoolNumbers(pos int) []int {
	ids := yearlySeasonPoolIDs(pos)
	out := make([]int, len(ids))
	for i, id := range ids {
		out[i] = id + 1
	}
	return out
}

func yearlySeasonPoolError(pos int) error {
	pool, ok := yearlySeasonPoolByPosition(pos)
	if !ok {
		return bizCode("yearly_cards_pool", "四季牌池不正确")
	}
	return bizCode("yearly_cards_pool", pool.Hint)
}

func checkYearlySeasonPools(cards []drawnCard) error {
	if len(cards) == yearlySeasonLegacy {
		return nil
	}
	if len(cards) != yearlySeasonNeed {
		return biz("牌面数据不完整")
	}
	for _, card := range cards {
		if !yearlyCardInSeasonPool(card.Position, card.CardID) {
			return yearlySeasonPoolError(card.Position)
		}
	}
	return nil
}

func yearlySeasonDrawsInPool(cards []drawnCard) bool {
	for _, card := range cards {
		if !yearlyCardInSeasonPool(card.Position, card.CardID) {
			return false
		}
	}
	return true
}

func yearlySeasonCardsReplaceable(existing []drawnCard, reportStatus string) bool {
	if reportStatus == "ready" || reportStatus == "generating" || len(existing) == 0 {
		return false
	}
	return !yearlySeasonDrawsInPool(existing)
}

func yearlySeasonPoolViews() []map[string]any {
	out := make([]map[string]any, 0, len(yearlySeasonPools))
	for _, pool := range yearlySeasonPools {
		item := map[string]any{
			"position":      pool.Position,
			"position_name": pool.PositionName,
			"card_pool":     pool.CardPool,
			"numbers":       yearlySeasonPoolNumbers(pool.Position),
		}
		if pool.Suit != "" {
			item["suit"] = pool.Suit
		}
		out = append(out, item)
	}
	return out
}

func yearlyAttachPool(card map[string]any) {
	posName, _ := card["position_name"].(string)
	if posName == "" {
		return
	}
	if _, _, season := seasonFace(posName); season || posName == "核心" {
		pos := cardPosition(card)
		if pool, ok := yearlySeasonPoolByPosition(pos); ok {
			card["card_pool"] = pool.CardPool
			if pool.Suit != "" {
				card["suit"] = pool.Suit
			}
		}
		return
	}
	card["card_pool"] = yearlyPoolFull78
}

func drawYearlySeasonCard(pos position, number int, pick bool) (drawnCard, error) {
	ids := yearlySeasonPoolIDs(pos.Index)
	if len(ids) == 0 {
		return drawnCard{}, biz("抽牌步骤不正确")
	}
	var def cardDef
	if pick {
		if number < 1 || number > 78 {
			return drawnCard{}, biz("灵数须为 1 到 78 的整数")
		}
		got, ok := cardByID(number - 1)
		if !ok {
			return drawnCard{}, biz("灵数须为 1 到 78 的整数")
		}
		if !yearlyCardInSeasonPool(pos.Index, got.ID) {
			return drawnCard{}, yearlySeasonPoolError(pos.Index)
		}
		def = got
	} else {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(len(ids))))
		if err != nil {
			return drawnCard{}, err
		}
		got, ok := cardByID(ids[int(n.Int64())])
		if !ok {
			return drawnCard{}, fmt.Errorf("season pool card %d", ids[int(n.Int64())])
		}
		def = got
	}
	ori := "upright"
	if !pick {
		bit, err := rand.Int(rand.Reader, big.NewInt(2))
		if err != nil {
			return drawnCard{}, err
		}
		if bit.Int64() == 1 {
			ori = "reversed"
		}
	}
	return drawnCard{
		Position:     pos.Index,
		PositionName: pos.Name,
		CardID:       def.ID,
		Name:         def.Name,
		Orientation:  ori,
		Number:       def.ID + 1,
	}, nil
}
