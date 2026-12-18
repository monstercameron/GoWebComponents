package localfirst

import (
	"testing"
	"uuid"
)

func TestAutoIDAndConstructors(t *testing.T) {
	idA := NewClientID()
	idB := NewClientID()
	if idA == "" || idB == "" || idA == idB {
		t.Fatalf("NewClientID produced invalid/colliding IDs: %q, %q", idA, idB)
	}
	parsedA, err := uuid.Parse(idA)
	if err != nil {
		t.Fatalf("NewClientID not valid UUID (%q): %v", idA, err)
	}
	if parsedA[6]>>4 != 7 {
		t.Fatalf("NewClientID expected UUIDv7, got version %d", parsedA[6]>>4)
	}

	r1 := NewAutoReplica()
	r2 := NewAutoReplica()
	if r1.Export().ID == "" || r2.Export().ID == "" || r1.Export().ID == r2.Export().ID {
		t.Fatalf("NewAutoReplica IDs not unique: %q, %q", r1.Export().ID, r2.Export().ID)
	}
	auth := NewAuthority()
	r1.Set("k", "v1")
	r2.Set("k", "v2")
	Sync(r1, auth)
	Sync(r2, auth)
	Sync(r1, auth)
	got1, ok1 := r1.Get("k")
	got2, ok2 := r2.Get("k")
	if !ok1 || !ok2 || got1 != got2 {
		t.Fatalf("auto replicas failed to converge: r1=(%q,%v) r2=(%q,%v)", got1, ok1, got2, ok2)
	}

	t1 := NewAutoText()
	t2 := NewAutoText()
	if t1.Export().Replica == "" || t2.Export().Replica == "" || t1.Export().Replica == t2.Export().Replica {
		t.Fatalf("NewAutoText IDs not unique: %q, %q", t1.Export().Replica, t2.Export().Replica)
	}
	t1.Insert(0, "hello")
	t2.Insert(0, "world")
	t1.Merge(t2)
	t2.Merge(t1)
	if t1.Value() != t2.Value() {
		t.Fatalf("auto texts failed to converge: %q vs %q", t1.Value(), t2.Value())
	}
}
