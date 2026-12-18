package domain

import "sort"

// SortMessageEntities orders entities the way Telegram sends them: by offset,
// the longer (enclosing) entity first. Clients walk entities in this order and
// skip one that starts before the previous, so appending server-detected
// entities without sorting hides them.
func SortMessageEntities(entities []MessageEntity) {
	sort.SliceStable(entities, func(i, j int) bool {
		if entities[i].Offset != entities[j].Offset {
			return entities[i].Offset < entities[j].Offset
		}
		return entities[i].Length > entities[j].Length
	})
}

// MessageEntitiesSorted reports whether entities are already in
// SortMessageEntities order.
func MessageEntitiesSorted(entities []MessageEntity) bool {
	for i := 1; i < len(entities); i++ {
		a, b := entities[i-1], entities[i]
		if b.Offset < a.Offset || (b.Offset == a.Offset && b.Length > a.Length) {
			return false
		}
	}
	return true
}
