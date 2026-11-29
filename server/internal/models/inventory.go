package models

import "time"

type InventoryItem struct {
	Serial      uint16    `bson:"serial" json:"serial"`
	ItemIndex   uint32    `bson:"item_index" json:"itemIndex"`
	Value       uint32    `bson:"value" json:"value"`
	State       uint8     `bson:"state" json:"state"`
	ItemType    uint8     `bson:"item_type" json:"itemType"`
	InstanceAux uint8     `bson:"instance_aux,omitempty" json:"instanceAux,omitempty"`
	ExpiresAt   time.Time `bson:"expires_at,omitempty" json:"expiresAt,omitempty"`
}

func (i InventoryItem) IsRental() bool { return !i.ExpiresAt.IsZero() }

func (i InventoryItem) IsExpired(now time.Time) bool {
	return i.IsRental() && !now.Before(i.ExpiresAt)
}

func (i InventoryItem) WireValue(now time.Time) uint32 {
	if !i.IsRental() {
		return i.Value
	}
	remaining := i.ExpiresAt.Sub(now)
	if remaining <= 0 {
		return 0
	}
	return uint32(remaining / time.Second)
}

type EquippedItem struct {
	Slot   uint8  `bson:"slot" json:"slot"`
	Serial uint16 `bson:"serial" json:"serial"`
}

// Loadout is the set of currently equipped items. The player equips
// one character per faction: an ATC character in SlotCharacterATC and a TF one in
// SlotCharacterTF. A character is an owned item whose faction is encoded in its
// ItemIndex (11xxxxxx = A.T.C., 12xxxxxx = T.F.).
type Loadout []EquippedItem

func (p *Player) ConsumeMaterials(need map[uint32]int, prefer ...uint16) (deleted []uint16, updated []InventoryItem, ok bool) {
	// Units held per material, across every stack.
	have := map[uint32]int{}
	for _, item := range p.Inventory {
		if _, wanted := need[item.ItemIndex]; wanted {
			have[item.ItemIndex] += unitsOf(item)
		}
	}
	for index, count := range need {
		if have[index] < count {
			return nil, nil, false
		}
	}

	// Take from the stacks the player picked first (prefer, the serials the
	// craft window sent), then from the rest in inventory order.
	order := make([]int, 0, len(p.Inventory))
	picked := map[uint16]bool{}
	for _, serial := range prefer {
		if serial != 0 {
			picked[serial] = true
		}
	}
	for i, item := range p.Inventory {
		if picked[item.Serial] {
			order = append(order, i)
		}
	}
	for i, item := range p.Inventory {
		if !picked[item.Serial] {
			order = append(order, i)
		}
	}

	remaining := make(map[uint32]int, len(need))
	for index, count := range need {
		remaining[index] = count
	}
	gone := map[int]bool{}
	for _, i := range order {
		item := p.Inventory[i]
		count := remaining[item.ItemIndex]
		if count <= 0 {
			continue
		}
		units := unitsOf(item)
		if units <= count {
			remaining[item.ItemIndex] = count - units
			gone[i] = true
			deleted = append(deleted, item.Serial)
			continue
		}
		remaining[item.ItemIndex] = 0
		p.Inventory[i].Value = uint32(units - count)
		updated = append(updated, p.Inventory[i])
	}
	next := make([]InventoryItem, 0, len(p.Inventory))
	for i, item := range p.Inventory {
		if !gone[i] {
			next = append(next, item)
		}
	}
	p.Inventory = next
	return deleted, updated, true
}

// unitsOf is how many units a stack holds (a plain item is one).
func unitsOf(item InventoryItem) int {
	if item.Value == 0 {
		return 1
	}
	return int(item.Value)
}

// SpentItem is the outcome of spending one unit of a stack: either the stack
// ran out and the item left the inventory, or it survived with one less unit.
type SpentItem struct {
	Serial    uint16
	UsedUp    bool
	Remaining InventoryItem
}

func (p *Player) SpendUnit(serial uint16) (SpentItem, bool) {
	return p.SpendUnits(serial, 1)
}

// SpendUnits takes n units from a stack, removing it when nothing is left.
// It spends nothing and reports false when the stack holds fewer than n.
func (p *Player) SpendUnits(serial uint16, n uint32) (SpentItem, bool) {
	if n == 0 {
		n = 1
	}
	for i := range p.Inventory {
		if p.Inventory[i].Serial != serial {
			continue
		}
		have := p.Inventory[i].Value
		if have < 1 {
			have = 1 // a plain item counts as one
		}
		if have < n {
			return SpentItem{}, false
		}
		if have == n {
			p.Inventory = append(p.Inventory[:i:i], p.Inventory[i+1:]...)
			return SpentItem{Serial: serial, UsedUp: true}, true
		}
		p.Inventory[i].Value = have - n
		return SpentItem{Serial: serial, Remaining: p.Inventory[i]}, true
	}
	return SpentItem{}, false
}

func (p Player) itemByIndex(itemIndex uint32) (InventoryItem, bool) {
	for _, item := range p.Inventory {
		if item.ItemIndex == itemIndex {
			return item, true
		}
	}
	return InventoryItem{}, false
}

type AttachedItem struct {
	ParentSerial uint16 `bson:"parent_serial" json:"parentSerial"`
	ChildSerial  uint16 `bson:"child_serial" json:"childSerial"`
	Slot         uint8  `bson:"slot" json:"slot"`
	// Off is a weapon part taken off its weapon. The record stays: the part
	// still belongs to that weapon (the client lists a weapon's parts by
	// their parent, and asks to put one back by the part's serial alone).
	Off bool `bson:"off,omitempty" json:"off,omitempty"`
}

type Attachments []AttachedItem

// Attach mounts child in parent's slot. Whatever was in that slot goes: a
// weapon part stays with the weapon, off (it can be put back); anything else
// is dropped.
func (a Attachments) Attach(parent, child uint16, slot uint8) Attachments {
	next := make(Attachments, 0, len(a)+1)
	for _, mounted := range a {
		switch {
		case mounted.ParentSerial == parent && mounted.ChildSerial == child:
			// replaced by the record added below
		case mounted.ParentSerial == parent && mounted.Slot == slot:
			if IsCustomSlot(slot) {
				mounted.Off = true
				next = append(next, mounted)
			}
		default:
			next = append(next, mounted)
		}
	}
	return append(next, AttachedItem{ParentSerial: parent, ChildSerial: child, Slot: slot})
}

// Parts are the records of a weapon part, on its weapon or off. There is one
// per weapon the part was bought for: buying a part again for another weapon
// adds to the same inventory item.
func (a Attachments) Parts(child uint16) []AttachedItem {
	var found []AttachedItem
	for _, mounted := range a {
		if mounted.ChildSerial == child && IsCustomSlot(mounted.Slot) {
			found = append(found, mounted)
		}
	}
	return found
}

// TakeOff takes a weapon part off its weapon and keeps it with the weapon.
func (a Attachments) TakeOff(child uint16) Attachments {
	next := make(Attachments, len(a))
	copy(next, a)
	for i := range next {
		if next[i].ChildSerial == child && IsCustomSlot(next[i].Slot) {
			next[i].Off = true
		}
	}
	return next
}

func (a Attachments) Detach(parent, child uint16) Attachments {
	next := make(Attachments, 0, len(a))
	for _, mounted := range a {
		if mounted.ParentSerial != parent || mounted.ChildSerial != child {
			next = append(next, mounted)
		}
	}
	return next
}

// Equip places serial in slot, replacing whatever occupied it (one item per slot).
func (l Loadout) Equip(slot uint8, serial uint16) Loadout {
	next := make(Loadout, 0, len(l)+1)
	for _, equipped := range l {
		if equipped.Slot != slot {
			next = append(next, equipped)
		}
	}
	return append(next, EquippedItem{Slot: slot, Serial: serial})
}

func IsCustomSlot(slot uint8) bool {
	return slot >= SlotCustomPartFirst && slot <= SlotCustomPartLast
}

func (a Attachments) CustomParts() Attachments { return a.filter(true) }

func (a Attachments) GearAndPerks() Attachments { return a.filter(false) }

func (a Attachments) filter(custom bool) Attachments {
	out := make(Attachments, 0, len(a))
	for _, mounted := range a {
		if IsCustomSlot(mounted.Slot) == custom {
			out = append(out, mounted)
		}
	}
	return out
}

// Equip slots. The two hero slots are the per-faction character
// selection; the rest are the shared loadout.
const (
	SlotCharacterATC    uint8 = 0x0B
	SlotCharacterTF     uint8 = 0x0C
	SlotWeaponFirst     uint8 = 0x15
	SlotWeaponLast      uint8 = 0x19
	SlotWearFirst       uint8 = 0x1F
	SlotWearLast        uint8 = 0x22
	SlotCustomPartFirst uint8 = 0x3D
	SlotCustomPartLast  uint8 = 0x42
	SlotPerkFirst       uint8 = 0x51
	SlotPerkLast        uint8 = 0x53
)

// ItemByIndex finds the first owned item of a catalog index.
func (p Player) ItemByIndex(itemIndex uint32) (InventoryItem, bool) {
	return p.itemByIndex(itemIndex)
}

// InUse reports whether an item is equipped or mounted on something.
func (p Player) InUse(serial uint16) bool {
	for _, equipped := range p.Loadout {
		if equipped.Serial == serial {
			return true
		}
	}
	for _, mounted := range p.Attachments {
		if mounted.ParentSerial == serial || mounted.ChildSerial == serial {
			return true
		}
	}
	return false
}

// RemoveItem drops an item from the inventory.
func (p *Player) RemoveItem(serial uint16) bool {
	for i, item := range p.Inventory {
		if item.Serial == serial {
			p.Inventory = append(p.Inventory[:i:i], p.Inventory[i+1:]...)
			return true
		}
	}
	return false
}

// Restack moves every item to the index stack(ItemIndex) says it belongs
// under. Items that land on the same mergeable index become one stack: counts
// add up and rental time adds on. Equip and mount references to a
// merged-away serial follow it to the surviving stack. It reports whether
// anything changed.
func (p *Player) Restack(stack func(uint32) uint32, mergeable func(uint32) bool, now time.Time) bool {
	targets := map[uint32]bool{}
	for _, item := range p.Inventory {
		if to := stack(item.ItemIndex); to != item.ItemIndex {
			targets[to] = true
		}
	}
	if len(targets) == 0 {
		return false
	}
	first := map[uint32]int{}
	moved := map[uint16]uint16{}
	next := make([]InventoryItem, 0, len(p.Inventory))
	for _, item := range p.Inventory {
		item.ItemIndex = stack(item.ItemIndex)
		if targets[item.ItemIndex] && mergeable(item.ItemIndex) {
			if at, ok := first[item.ItemIndex]; ok && next[at].IsRental() == item.IsRental() {
				if item.IsRental() {
					if left := item.ExpiresAt.Sub(now); left > 0 {
						if next[at].ExpiresAt.Before(now) {
							next[at].ExpiresAt = now
						}
						next[at].ExpiresAt = next[at].ExpiresAt.Add(left)
					}
				} else {
					next[at].Value += item.Value
				}
				moved[item.Serial] = next[at].Serial
				continue
			}
			if _, ok := first[item.ItemIndex]; !ok {
				first[item.ItemIndex] = len(next)
			}
		}
		next = append(next, item)
	}
	p.Inventory = next
	for i := range p.Loadout {
		if to, ok := moved[p.Loadout[i].Serial]; ok {
			p.Loadout[i].Serial = to
		}
	}
	for i := range p.Attachments {
		if to, ok := moved[p.Attachments[i].ChildSerial]; ok {
			p.Attachments[i].ChildSerial = to
		}
		if to, ok := moved[p.Attachments[i].ParentSerial]; ok {
			p.Attachments[i].ParentSerial = to
		}
	}
	return true
}

// CharacterSerialForTeam is the serial of the character a player wears on a
// room team (1 = T.F., 2 = A.T.C.); with that faction's slot empty it falls
// back to the other faction's character, as the match host does.
func (p Player) CharacterSerialForTeam(team uint8) uint16 {
	slots := []uint8{SlotCharacterTF, SlotCharacterATC}
	if team == 2 {
		slots[0], slots[1] = slots[1], slots[0]
	}
	for _, slot := range slots {
		for _, equipped := range p.Loadout {
			if equipped.Slot == slot && equipped.Serial != 0 {
				return equipped.Serial
			}
		}
	}
	return 0
}
