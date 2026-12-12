package tag

import (
	"testing"

	"github.com/bhavyajaix/BalkanID-filevault/internal/database"
	"github.com/bhavyajaix/BalkanID-filevault/internal/permission"
	"github.com/bhavyajaix/BalkanID-filevault/internal/testutil"
	"gorm.io/gorm"
)

func testService(t *testing.T, db *gorm.DB) TagService {
	t.Helper()
	return NewTagService(NewTagRepository(db), permission.NewRepository(db))
}

func seedUser(t *testing.T, db *gorm.DB, username, email string) database.User {
	t.Helper()
	u := database.User{Username: username, Email: email, PasswordHash: "x"}
	if err := db.Create(&u).Error; err != nil {
		t.Fatalf("seed user: %v", err)
	}
	return u
}

func TestAddTagAccess(t *testing.T) {
	db := testutil.TestDB(t, "filevault_test_tag")
	svc := testService(t, db)
	permRepo := permission.NewRepository(db)
	owner := seedUser(t, db, "owner", "owner@example.com")
	guest := seedUser(t, db, "guest", "guest@example.com")
	stranger := seedUser(t, db, "stranger", "stranger@example.com")

	res := database.Resource{OwnerID: owner.ID, Name: "f.txt", Type: database.File}
	if err := db.Create(&res).Error; err != nil {
		t.Fatalf("seed resource: %v", err)
	}

	if _, err := svc.AddTag(res.ID, stranger.ID, "nope"); err == nil {
		t.Error("tag by stranger: expected access denied, got nil")
	}

	if err := permRepo.CreateOrUpdate(&database.Permission{ResourceID: res.ID, UserID: guest.ID, Role: database.Viewer}); err != nil {
		t.Fatalf("grant: %v", err)
	}
	tagged, err := svc.AddTag(res.ID, guest.ID, "shared")
	if err != nil {
		t.Errorf("tag by granted user should succeed: %v", err)
	} else if len(tagged.Tags) != 1 || tagged.Tags[0].Name != "shared" {
		t.Errorf("unexpected tags after add: %+v", tagged.Tags)
	}

	tagged, err = svc.AddTag(res.ID, owner.ID, "mine")
	if err != nil {
		t.Fatalf("tag by owner should succeed: %v", err)
	}
	if len(tagged.Tags) != 2 {
		t.Errorf("expected 2 tags, got %d", len(tagged.Tags))
	}
}

func TestRemoveTagAccess(t *testing.T) {
	db := testutil.TestDB(t, "filevault_test_tag")
	svc := testService(t, db)
	owner := seedUser(t, db, "owner", "owner@example.com")
	stranger := seedUser(t, db, "stranger", "stranger@example.com")

	res := database.Resource{OwnerID: owner.ID, Name: "f.txt", Type: database.File}
	if err := db.Create(&res).Error; err != nil {
		t.Fatalf("seed resource: %v", err)
	}
	tagged, err := svc.AddTag(res.ID, owner.ID, "temp")
	if err != nil {
		t.Fatalf("seed tag: %v", err)
	}
	tagID := tagged.Tags[len(tagged.Tags)-1].ID

	if _, err := svc.RemoveTag(res.ID, stranger.ID, tagID); err == nil {
		t.Fatal("untag by stranger: expected access denied, got nil")
	}
	cleaned, err := svc.RemoveTag(res.ID, owner.ID, tagID)
	if err != nil {
		t.Fatalf("untag by owner should succeed: %v", err)
	}
	if len(cleaned.Tags) != 0 {
		t.Errorf("expected 0 tags, got %d", len(cleaned.Tags))
	}
}
