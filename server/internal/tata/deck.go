package tata

import (
	"crypto/rand"
	"fmt"
	"math/big"
	"strings"
)

type position struct {
	Index   int    `json:"index"`
	Name    string `json:"name"`
	Meaning string `json:"meaning"`
}

// Rider-Waite order: Strength is VIII, Justice is XI.
var majors = []string{
	"愚者", "魔术师", "女祭司", "女皇", "皇帝", "教皇", "恋人", "战车",
	"力量", "隐者", "命运之轮", "正义", "倒吊人", "死神", "节制", "恶魔",
	"高塔", "星星", "月亮", "太阳", "审判", "世界",
}

var suits = []string{"权杖", "圣杯", "宝剑", "星币"}
var ranks = []string{"王牌", "二", "三", "四", "五", "六", "七", "八", "九", "十", "侍从", "骑士", "王后", "国王"}

type cardDef struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
}

func deck() []cardDef {
	out := make([]cardDef, 0, 78)
	for i, name := range majors {
		out = append(out, cardDef{ID: i, Name: name})
	}
	for _, suit := range suits {
		for _, rank := range ranks {
			out = append(out, cardDef{ID: len(out), Name: suit + rank})
		}
	}
	if len(out) != 78 {
		panic(fmt.Sprintf("deck size %d", len(out)))
	}
	if out[8].Name != "力量" || out[11].Name != "正义" {
		panic("rider-waite order broken")
	}
	return out
}

func cardByName(name string) (cardDef, bool) {
	name = strings.TrimSpace(name)
	if strings.HasSuffix(name, "一") {
		ace := strings.TrimSuffix(name, "一") + "王牌"
		if card, ok := cardByExactName(ace); ok {
			return card, true
		}
	}
	return cardByExactName(name)
}

func cardByExactName(name string) (cardDef, bool) {
	for _, card := range deck() {
		if card.Name == name {
			return card, true
		}
	}
	return cardDef{}, false
}

func cardByID(id int) (cardDef, bool) {
	all := deck()
	if id < 0 || id >= len(all) || all[id].ID != id {
		return cardDef{}, false
	}
	return all[id], true
}

func knownCardName(name string) bool {
	_, ok := cardByName(name)
	return ok
}

type drawnCard struct {
	Position     int    `json:"position"`
	PositionName string `json:"position_name"`
	CardID       int    `json:"card_id"`
	Name         string `json:"name"`
	Orientation  string `json:"orientation"`
	Number       int    `json:"number,omitempty"`
}

type numerologySlot struct {
	Number      int    `json:"number"`
	CardID      int    `json:"card_id"`
	Name        string `json:"name"`
	Orientation string `json:"orientation"`
}

func drawCards(positions []position) ([]drawnCard, error) {
	return drawCardsSkipping(positions, nil)
}

func drawCardsSkipping(positions []position, skip map[int]bool) ([]drawnCard, error) {
	all := deck()
	order := make([]int, len(all))
	for i := range order {
		order[i] = i
	}
	for i := len(order) - 1; i > 0; i-- {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(i+1)))
		if err != nil {
			return nil, err
		}
		j := int(n.Int64())
		order[i], order[j] = order[j], order[i]
	}
	picked := make([]cardDef, 0, len(positions))
	for _, idx := range order {
		c := all[idx]
		if skip[c.ID] {
			continue
		}
		picked = append(picked, c)
		if len(picked) == len(positions) {
			break
		}
	}
	if len(picked) < len(positions) {
		return nil, biz("可用牌不足")
	}
	out := make([]drawnCard, len(positions))
	for i, pos := range positions {
		bit, err := rand.Int(rand.Reader, big.NewInt(2))
		if err != nil {
			return nil, err
		}
		ori := "upright"
		if bit.Int64() == 1 {
			ori = "reversed"
		}
		c := picked[i]
		out[i] = drawnCard{
			Position:     pos.Index,
			PositionName: pos.Name,
			CardID:       c.ID,
			Name:         c.Name,
			Orientation:  ori,
		}
	}
	return out, nil
}

// drawCardsNumerology is the yearly pick map: number N is Rider-Waite card N,
// upright. A reading's numerology draw uses a persisted 78-card map instead.
func drawCardsNumerology(positions []position, numbers []int) ([]drawnCard, error) {
	return drawCardsNumerologySkipping(positions, numbers, nil)
}

func drawCardsNumerologySkipping(positions []position, numbers []int, skip map[int]bool) ([]drawnCard, error) {
	if len(numbers) != len(positions) {
		return nil, biz("灵数个数必须与牌阵牌位数一致")
	}
	seen := make(map[int]bool, len(numbers))
	all := deck()
	out := make([]drawnCard, len(positions))
	for i, pos := range positions {
		n := numbers[i]
		if n < 1 || n > 78 {
			return nil, biz("灵数须为 1 到 78 的整数")
		}
		if seen[n] {
			return nil, biz("灵数不能重复")
		}
		seen[n] = true
		c := all[n-1]
		if skip[c.ID] {
			return nil, biz("这张牌已经用过")
		}
		out[i] = drawnCard{
			Position:     pos.Index,
			PositionName: pos.Name,
			CardID:       c.ID,
			Name:         c.Name,
			Orientation:  "upright",
		}
	}
	return out, nil
}

func newNumerologyMap() ([]numerologySlot, error) {
	all := deck()
	order := make([]int, len(all))
	for i := range order {
		order[i] = i
	}
	for i := len(order) - 1; i > 0; i-- {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(i+1)))
		if err != nil {
			return nil, err
		}
		j := int(n.Int64())
		order[i], order[j] = order[j], order[i]
	}
	out := make([]numerologySlot, len(all))
	for i, idx := range order {
		c := all[idx]
		out[i] = numerologySlot{Number: i + 1, CardID: c.ID, Name: c.Name}
	}
	if err := assignMixedOrientations(out); err != nil {
		return nil, err
	}
	return out, nil
}

func assignMixedOrientations(out []numerologySlot) error {
	for {
		upright, reversed := 0, 0
		for i := range out {
			bit, err := rand.Int(rand.Reader, big.NewInt(2))
			if err != nil {
				return err
			}
			ori := "upright"
			upright++
			if bit.Int64() == 1 {
				ori = "reversed"
				upright--
				reversed++
			}
			out[i].Orientation = ori
		}
		if upright > 0 && reversed > 0 {
			return nil
		}
	}
}

func cardsFromNumerologyMap(slots []numerologySlot, numbers []int, positions []position) ([]drawnCard, error) {
	if len(numbers) == 0 {
		return nil, biz("请输入灵数")
	}
	if len(slots) != 78 {
		return nil, biz("灵数映射不完整")
	}
	byNumber := make(map[int]numerologySlot, len(slots))
	seenCard := make(map[int]bool, len(slots))
	for _, slot := range slots {
		if slot.Number < 1 || slot.Number > 78 || byNumber[slot.Number].Number != 0 || seenCard[slot.CardID] {
			return nil, biz("灵数映射不完整")
		}
		byNumber[slot.Number] = slot
		seenCard[slot.CardID] = true
	}
	seen := make(map[int]bool, len(numbers))
	out := make([]drawnCard, len(numbers))
	for i, n := range numbers {
		if n < 1 || n > 78 {
			return nil, biz("灵数须为 1 到 78 的整数")
		}
		if seen[n] {
			return nil, biz("灵数不能重复")
		}
		seen[n] = true
		slot := byNumber[n]
		pos := position{Index: i + 1}
		if i < len(positions) {
			pos = positions[i]
		}
		out[i] = drawnCard{
			Position: pos.Index, PositionName: pos.Name,
			CardID: slot.CardID, Name: slot.Name, Orientation: slot.Orientation, Number: n,
		}
	}
	return out, nil
}
