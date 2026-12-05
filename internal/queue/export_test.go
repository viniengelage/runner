package queue

import "time"

// SetManagedTTL changes how long the store trusts its "any managed queue?"
// answer. Tests only.
func (s *Store) SetManagedTTL(d time.Duration) { s.managedTTL = d }
