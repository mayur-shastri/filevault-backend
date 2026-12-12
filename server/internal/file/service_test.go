package file

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/99designs/gqlgen/graphql"
	"github.com/bhavyajaix/BalkanID-filevault/internal/database"
	"github.com/bhavyajaix/BalkanID-filevault/internal/permission"
	"github.com/bhavyajaix/BalkanID-filevault/internal/testutil"
	"github.com/bhavyajaix/BalkanID-filevault/internal/user"
	"gorm.io/gorm"
)

func testService(t *testing.T, db *gorm.DB, storage string) Service {
	t.Helper()
	return NewService(
		NewRepository(db),
		user.NewRepository(db),
		db,
		storage,
		permission.NewRepository(db),
	)
}

func seedUser(t *testing.T, db *gorm.DB, username, email string) database.User {
	t.Helper()
	u := database.User{Username: username, Email: email, PasswordHash: "x"}
	if err := db.Create(&u).Error; err != nil {
		t.Fatalf("seed user: %v", err)
	}
	return u
}

func seedFolder(t *testing.T, db *gorm.DB, ownerID uint, name string) database.Resource {
	t.Helper()
	f := database.Resource{OwnerID: ownerID, Name: name, Type: database.Folder}
	if err := db.Create(&f).Error; err != nil {
		t.Fatalf("seed folder: %v", err)
	}
	return f
}

// seedUpload writes content to a temp file and uploads it through the service.
func seedUpload(t *testing.T, svc Service, ownerID uint, parentID *uint, name, content string) *database.Resource {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("seed file: %v", err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatalf("open seed file: %v", err)
	}
	defer f.Close()
	res, err := svc.UploadFile(UploadParams{
		Upload:   graphql.Upload{File: f, Filename: name, Size: int64(len(content)), ContentType: "text/plain"},
		OwnerID:  ownerID,
		ParentID: parentID,
	})
	if err != nil {
		t.Fatalf("seed upload: %v", err)
	}
	return res
}

func userCounters(t *testing.T, db *gorm.DB, userID uint) (logical, dedup int) {
	t.Helper()
	var u database.User
	if err := db.First(&u, userID).Error; err != nil {
		t.Fatalf("read user: %v", err)
	}
	return u.StorageUsed, u.DeduplicationStorageUsed
}

func TestUploadFileRejectsBadParent(t *testing.T) {
	db := testutil.TestDB(t, "filevault_test_file")
	svc := testService(t, db, t.TempDir())
	u1 := seedUser(t, db, "u1", "u1@example.com")
	u2 := seedUser(t, db, "u2", "u2@example.com")
	ownFolder := seedFolder(t, db, u1.ID, "mine")
	foreignFolder := seedFolder(t, db, u2.ID, "theirs")
	ownFile := seedUpload(t, svc, u1.ID, nil, "f.txt", "hello")

	uploadTo := func(parentID *uint) error {
		path := filepath.Join(t.TempDir(), "n.txt")
		if err := os.WriteFile(path, []byte("new"), 0o600); err != nil {
			t.Fatalf("seed file: %v", err)
		}
		f, err := os.Open(path)
		if err != nil {
			t.Fatalf("open seed file: %v", err)
		}
		defer f.Close()
		_, err = svc.UploadFile(UploadParams{
			Upload:   graphql.Upload{File: f, Filename: "n.txt", Size: 3, ContentType: "text/plain"},
			OwnerID:  u1.ID,
			ParentID: parentID,
		})
		return err
	}

	if err := uploadTo(&foreignFolder.ID); err == nil || !strings.Contains(err.Error(), "access denied") {
		t.Errorf("foreign folder upload: expected access denied, got %v", err)
	}
	if err := uploadTo(&ownFile.ID); err == nil || !strings.Contains(err.Error(), "into a folder") {
		t.Errorf("file-as-parent upload: expected folder error, got %v", err)
	}
	missing := uint(99999)
	if err := uploadTo(&missing); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Errorf("missing parent upload: expected not-found, got %v", err)
	}
	if err := uploadTo(&ownFolder.ID); err != nil {
		t.Errorf("own folder upload should succeed, got %v", err)
	}
	if err := uploadTo(nil); err != nil {
		t.Errorf("root upload should succeed, got %v", err)
	}
}

func TestMoveFileValidatesDestination(t *testing.T) {
	db := testutil.TestDB(t, "filevault_test_file")
	svc := testService(t, db, t.TempDir())
	u1 := seedUser(t, db, "u1", "u1@example.com")
	u2 := seedUser(t, db, "u2", "u2@example.com")
	ownFolder := seedFolder(t, db, u1.ID, "mine")
	foreignFolder := seedFolder(t, db, u2.ID, "theirs")
	f := seedUpload(t, svc, u1.ID, nil, "f.txt", "hello")

	if _, err := svc.MoveFile(f.ID, u1.ID, &foreignFolder.ID); err == nil {
		t.Error("move into foreign folder: expected error, got nil")
	}
	other := seedUpload(t, svc, u1.ID, nil, "g.txt", "world")
	if _, err := svc.MoveFile(f.ID, u1.ID, &other.ID); err == nil {
		t.Error("move into a file: expected error, got nil")
	}
	moved, err := svc.MoveFile(f.ID, u1.ID, &ownFolder.ID)
	if err != nil {
		t.Fatalf("move into own folder should succeed: %v", err)
	}
	if moved.ParentID == nil || *moved.ParentID != ownFolder.ID {
		t.Errorf("parent not updated: %+v", moved.ParentID)
	}
	if _, err := svc.MoveFile(f.ID, u2.ID, nil); err == nil {
		t.Error("move by non-owner: expected error, got nil")
	}
}

func TestDeleteFileReleasesStorage(t *testing.T) {
	db := testutil.TestDB(t, "filevault_test_file")
	svc := testService(t, db, t.TempDir())
	u1 := seedUser(t, db, "u1", "u1@example.com")

	f := seedUpload(t, svc, u1.ID, nil, "f.txt", "hello storage") // 13 bytes
	if logical, dedup := userCounters(t, db, u1.ID); logical != 13 || dedup != 13 {
		t.Fatalf("after upload counters = %d/%d, want 13/13", logical, dedup)
	}
	if err := svc.DeleteFile(f.ID, u1.ID); err != nil {
		t.Fatalf("delete failed: %v", err)
	}
	if logical, dedup := userCounters(t, db, u1.ID); logical != 0 || dedup != 0 {
		t.Errorf("after delete counters = %d/%d, want 0/0", logical, dedup)
	}
	var remaining int64
	db.Model(&database.PhysicalFile{}).Count(&remaining)
	if remaining != 0 {
		t.Errorf("physical file row should be garbage-collected, %d remain", remaining)
	}
}

func TestDeleteSharedFileKeepsPhysicalAccounting(t *testing.T) {
	db := testutil.TestDB(t, "filevault_test_file")
	svc := testService(t, db, t.TempDir())
	u1 := seedUser(t, db, "u1", "u1@example.com")
	u2 := seedUser(t, db, "u2", "u2@example.com")

	content := "shared bytes!" // 13 bytes
	f1 := seedUpload(t, svc, u1.ID, nil, "a.txt", content)
	seedUpload(t, svc, u2.ID, nil, "b.txt", content)

	if logical, dedup := userCounters(t, db, u1.ID); logical != 13 || dedup != 13 {
		t.Fatalf("u1 counters = %d/%d, want 13/13", logical, dedup)
	}
	if logical, dedup := userCounters(t, db, u2.ID); logical != 13 || dedup != 0 {
		t.Fatalf("u2 counters = %d/%d, want 13/0", logical, dedup)
	}

	// First uploader deletes while the file is still shared: logical bytes
	// drop, physical attribution stays until the last reference goes.
	if err := svc.DeleteFile(f1.ID, u1.ID); err != nil {
		t.Fatalf("delete failed: %v", err)
	}
	if logical, dedup := userCounters(t, db, u1.ID); logical != 0 || dedup != 13 {
		t.Errorf("u1 after shared delete = %d/%d, want 0/13", logical, dedup)
	}
	var remaining int64
	db.Model(&database.PhysicalFile{}).Count(&remaining)
	if remaining != 1 {
		t.Errorf("physical file must survive while referenced, %d rows", remaining)
	}
}

func TestDeleteFileRejectsNonOwner(t *testing.T) {
	db := testutil.TestDB(t, "filevault_test_file")
	svc := testService(t, db, t.TempDir())
	u1 := seedUser(t, db, "u1", "u1@example.com")
	u2 := seedUser(t, db, "u2", "u2@example.com")
	f := seedUpload(t, svc, u1.ID, nil, "f.txt", "hello")

	if err := svc.DeleteFile(f.ID, u2.ID); err == nil {
		t.Fatal("delete by non-owner: expected error, got nil")
	}
}

func TestGetFileByIDPermissionOrder(t *testing.T) {
	db := testutil.TestDB(t, "filevault_test_file")
	svc := testService(t, db, t.TempDir())
	permRepo := permission.NewRepository(db)
	u1 := seedUser(t, db, "u1", "u1@example.com")
	u2 := seedUser(t, db, "u2", "u2@example.com")
	u3 := seedUser(t, db, "u3", "u3@example.com")

	f := seedUpload(t, svc, u1.ID, nil, "f.txt", "hello")
	if f.ID == u2.ID {
		t.Fatal("test needs distinct resource and user IDs")
	}
	if err := permRepo.CreateOrUpdate(&database.Permission{ResourceID: f.ID, UserID: u2.ID, Role: database.Viewer}); err != nil {
		t.Fatalf("grant: %v", err)
	}

	// Regression: the lookup once passed (userID, resourceID) in the wrong
	// order, so any non-owner with distinct IDs was denied.
	dl, err := svc.GetFileByID(f.ID, u2.ID)
	if err != nil {
		t.Fatalf("granted user should download, got %v", err)
	}
	buf := make([]byte, 5)
	if _, err := dl.Content.Read(buf); err != nil {
		t.Fatalf("read download: %v", err)
	}
	_ = dl.Content.Close()
	if string(buf) != "hello" {
		t.Errorf("download content = %q, want %q", buf, "hello")
	}

	if _, err := svc.GetFileByID(f.ID, u3.ID); err == nil {
		t.Error("stranger download: expected access denied, got nil")
	}
}
