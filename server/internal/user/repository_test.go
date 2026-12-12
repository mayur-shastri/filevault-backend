package user

import (
	"testing"

	"github.com/bhavyajaix/BalkanID-filevault/internal/database"
	"github.com/bhavyajaix/BalkanID-filevault/internal/testutil"
)

func TestStorageCounters(t *testing.T) {
	db := testutil.TestDB(t, "filevault_test_user")
	repo := NewRepository(db)

	u := database.User{Username: "u", Email: "u@example.com", PasswordHash: "x"}
	if err := db.Create(&u).Error; err != nil {
		t.Fatalf("seed user: %v", err)
	}
	read := func() database.User {
		t.Helper()
		var got database.User
		if err := db.First(&got, u.ID).Error; err != nil {
			t.Fatalf("read user: %v", err)
		}
		return got
	}

	if err := repo.IncrementBothStorageTypes(db, u.ID, 100); err != nil {
		t.Fatalf("increment both: %v", err)
	}
	if got := read(); got.StorageUsed != 100 || got.DeduplicationStorageUsed != 100 {
		t.Fatalf("after increment = %d/%d, want 100/100", got.StorageUsed, got.DeduplicationStorageUsed)
	}

	if err := repo.IncrementStorageUsed(db, u.ID, 50); err != nil {
		t.Fatalf("increment logical: %v", err)
	}
	if got := read(); got.StorageUsed != 150 || got.DeduplicationStorageUsed != 100 {
		t.Fatalf("after logical increment = %d/%d, want 150/100", got.StorageUsed, got.DeduplicationStorageUsed)
	}

	if err := repo.DecrementStorageUsed(db, u.ID, 50); err != nil {
		t.Fatalf("decrement logical: %v", err)
	}
	if got := read(); got.StorageUsed != 100 || got.DeduplicationStorageUsed != 100 {
		t.Fatalf("after logical decrement = %d/%d, want 100/100", got.StorageUsed, got.DeduplicationStorageUsed)
	}

	if err := repo.DecrementDedupStorageUsed(db, u.ID, 100); err != nil {
		t.Fatalf("decrement dedup: %v", err)
	}
	if got := read(); got.StorageUsed != 100 || got.DeduplicationStorageUsed != 0 {
		t.Fatalf("after dedup decrement = %d/%d, want 100/0", got.StorageUsed, got.DeduplicationStorageUsed)
	}
}
