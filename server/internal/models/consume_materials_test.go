package models

import "testing"

func TestConsumeMaterialsSpansStacksAndPrefersPicked(t *testing.T) {
	p := Player{Inventory: []InventoryItem{
		{Serial: 1, ItemIndex: 7, Value: 3},
		{Serial: 2, ItemIndex: 7, Value: 2},
		{Serial: 3, ItemIndex: 8, Value: 1},
	}}
	// 5 units of 7 are only there across both stacks; the player picked 2.
	deleted, updated, ok := p.ConsumeMaterials(map[uint32]int{7: 4, 8: 1}, 2)
	if !ok {
		t.Fatal("two stacks together hold enough")
	}
	if len(deleted) != 2 || deleted[0] != 2 || deleted[1] != 3 {
		t.Fatalf("deleted %v, want the picked stack 2 and item 3", deleted)
	}
	if len(updated) != 1 || updated[0].Serial != 1 || updated[0].Value != 1 {
		t.Fatalf("updated %+v, want stack 1 down to 1", updated)
	}
	if _, _, ok := p.ConsumeMaterials(map[uint32]int{7: 2}); ok {
		t.Fatal("only 1 unit of 7 is left")
	}
}

func TestRankStateTracksTheDayChange(t *testing.T) {
	var r RankState
	if c, _ := r.Observe(10, 20261120); c != 0 {
		t.Fatalf("first sighting change %d", c)
	}
	if c, _ := r.Observe(7, 20261120); c != 3 {
		t.Fatalf("climbed 10 -> 7 the same day: change %d, want 3", c)
	}
	// Next day starts from yesterday's last rank (7).
	if c, _ := r.Observe(9, 20261121); c != -2 {
		t.Fatalf("next day 7 -> 9: change %d, want -2", c)
	}
}
