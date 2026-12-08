package customfields

// Register adds an entity type a pack's records carry custom fields on (the
// non-conformities and CAPA of quality_nc register theirs). Called from init
// functions only: the registry is read without a lock afterwards. A key
// registered twice panics at start-up.
func Register(e *Entity) {
	if _, dup := byKey[e.Key]; dup {
		panic("customfields: entity " + e.Key + " registered twice")
	}
	entities = append(entities, *e)
	// The slice may have moved: every pointer is taken again.
	for i := range entities {
		byKey[entities[i].Key] = &entities[i]
	}
}
