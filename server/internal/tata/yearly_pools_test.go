package tata

import "testing"

func TestYearlySeasonPoolsCoverDeck(t *testing.T) {
	seen := map[int]bool{}
	for _, pool := range yearlySeasonPools {
		ids := yearlySeasonPoolIDs(pool.Position)
		if pool.CardPool == yearlyPoolMajor22 && len(ids) != 22 {
			t.Fatalf("major pool: %d", len(ids))
		}
		if pool.CardPool != yearlyPoolMajor22 && len(ids) != 14 {
			t.Fatalf("%s: %d", pool.CardPool, len(ids))
		}
		for _, id := range ids {
			if seen[id] {
				t.Fatalf("overlap card %d", id)
			}
			seen[id] = true
		}
	}
	if len(seen) != 78 {
		t.Fatalf("covered %d", len(seen))
	}
}

func TestYearlySeasonCardsReplaceable(t *testing.T) {
	mixed := []drawnCard{
		{Position: 1, CardID: 0},
		{Position: 2, CardID: 15},
		{Position: 3, CardID: 34},
		{Position: 4, CardID: 67},
		{Position: 5, CardID: 21},
	}
	if !yearlySeasonCardsReplaceable(mixed, "pending") {
		t.Fatal("ungenerated mixed cards should be replaceable")
	}
	if yearlySeasonCardsReplaceable(mixed, "ready") {
		t.Fatal("ready mixed cards stay readable")
	}
	valid := []drawnCard{
		{Position: 1, CardID: 22},
		{Position: 2, CardID: 36},
		{Position: 3, CardID: 50},
		{Position: 4, CardID: 64},
		{Position: 5, CardID: 11},
	}
	if yearlySeasonCardsReplaceable(valid, "pending") {
		t.Fatal("valid cards stay fixed")
	}
}

func TestDrawYearlySeasonCardPool(t *testing.T) {
	card, err := drawYearlySeasonCard(yearlySeasonPositions[0], 23, true)
	if err != nil || card.Name != "权杖王牌" || card.Orientation != "upright" {
		t.Fatalf("spring pick: %#v %v", card, err)
	}
	if _, err := drawYearlySeasonCard(yearlySeasonPositions[0], 1, true); err == nil {
		t.Fatal("spring should reject fool")
	}
	for i := 0; i < 20; i++ {
		got, err := drawYearlySeasonCard(yearlySeasonPositions[4], 0, false)
		if err != nil || !yearlyCardInSeasonPool(5, got.CardID) {
			t.Fatalf("core random: %#v %v", got, err)
		}
	}
}
