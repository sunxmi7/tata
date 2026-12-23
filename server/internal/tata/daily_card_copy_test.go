package tata

import "testing"

func TestDailyCardCopyMatchesDeck(t *testing.T) {
	if len(dailyCardCopies) != 78 {
		t.Fatalf("copies %d", len(dailyCardCopies))
	}
	for _, card := range deck() {
		item, ok := dailyCardCopies[card.Name]
		if !ok {
			t.Fatalf("missing copy %s", card.Name)
		}
		if item.UprightMessage == "" || item.ReversedMessage == "" || item.UprightYi == "" || item.ReversedYi == "" {
			t.Fatalf("empty copy %s", card.Name)
		}
	}
}

func TestCardByNameAcceptsAceAlias(t *testing.T) {
	for _, suit := range []string{"权杖", "圣杯", "宝剑", "星币"} {
		got, ok := cardByName(suit + "一")
		if !ok || got.Name != suit+"王牌" {
			t.Fatalf("%s一 -> %#v ok=%v", suit, got, ok)
		}
		official, ok := cardByName(suit + "王牌")
		if !ok || official.ID != got.ID {
			t.Fatalf("ace id %s %#v %#v", suit, got, official)
		}
	}
	cards, err := normalizeDailyCards([]drawnCard{{Name: "宝剑一", Orientation: "reversed"}}, "今日")
	if err != nil || len(cards) != 1 || cards[0].Name != "宝剑王牌" || cards[0].Orientation != "reversed" {
		t.Fatalf("daily alias %#v %v", cards, err)
	}
}

func TestDailyLibraryCopyUsesOrientation(t *testing.T) {
	cfg := map[string]string{
		cardYiKey("愚者"):                       "运营覆盖",
		cardCopyKey("愚者", "upright_message"):  "正位寄语",
		cardCopyKey("愚者", "upright_yi"):       "今日宜：正位",
		cardCopyKey("愚者", "reversed_message"): "逆位寄语",
		cardCopyKey("愚者", "reversed_yi"):      "今日宜：逆位",
	}
	msg, yi := dailyLibraryCopy(cfg, "愚者", "")
	if msg != "正位寄语" || yi != "运营覆盖" {
		t.Fatalf("upright %#v %#v", msg, yi)
	}
	msg, yi = dailyLibraryCopy(cfg, "愚者", "reversed")
	if msg != "逆位寄语" || yi != "今日宜：逆位" {
		t.Fatalf("reversed %#v %#v", msg, yi)
	}
}
