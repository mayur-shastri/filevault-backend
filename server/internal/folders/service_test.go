package folders_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/99designs/gqlgen/graphql"
	"github.com/bhavyajaix/BalkanID-filevault/internal/database"
	"github.com/bhavyajaix/BalkanID-filevault/internal/file"
	"github.com/bhavyajaix/BalkanID-filevault/internal/folders"
	"github.com/bhavyajaix/BalkanID-filevault/internal/permission"
	"github.com/bhavyajaix/BalkanID-filevault/internal/testutil"
	"github.com/bhavyajaix/BalkanID-filevault/internal/user"
	"gorm.io/gorm"
)

func testService(t *testing.T, db *gorm.DB, storage string) (folders.Service, file.Service) {
	t.Helper()
	fileSvc := file.NewService(
		file.NewRepository(db),
		user.NewRepository(db),
		db,
		storage,
		permission.NewRepository(db),
	)
	svc := folders.NewService(folders.NewRepository(db), permission.NewRepository(db), fileSvc)
	return svc, fileSvc
}

func seedUser(t *testing.T, db *gorm.DB, username, email string) database.User {
	t.Helper()
	u := database.User{Username: username, Email: email, PasswordHash: "x"}
	if err := db.Create(&u).Error; err != nil {
		t.Fatalf("seed user: %v", err)
	}
	return u
}

func uploadFile(t *testing.T, fileSvc file.Service, ownerID uint, parentID *uint, name, content string) *database.Resource {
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
	res, err := fileSvc.UploadFile(file.UploadParams{
		Upload:   graphql.Upload{File: f, Filename: name, Size: int64(len(content)), ContentType: "text/plain"},
		OwnerID:  ownerID,
		ParentID: parentID,
	})
	if err != nil {
		t.Fatalf("seed upload: %v", err)
	}
	return res
}

func TestGetResourcesAccess(t *testing.T) {
	db := testutil.TestDB(t, "filevault_test_folders")
	svc, _ := testService(t, db, t.TempDir())
	permRepo := permission.NewRepository(db)
	u1 := seedUser(t, db, "u1", "u1@example.com")
	u2 := seedUser(t, db, "u2", "u2@example.com")

	mine, err := svc.CreateFolder(testutil.UserCtx(u1.ID), "mine", nil)
	if err != nil {
		t.Fatalf("create folder: %v", err)
	}

	if _, err := svc.GetResources(testutil.UserCtx(u2.ID), &mine.ID); err == nil {
		t.Error("listing foreign folder: expected access denied, got nil")
	}
	kids, err := svc.GetResources(testutil.UserCtx(u1.ID), &mine.ID)
	if err != nil {
		t.Errorf("owner listing should succeed: %v", err)
	} else if len(kids) != 0 {
		t.Errorf("expected empty folder, got %d children", len(kids))
	}

	// A user with an explicit grant may list the shared folder.
	if err := permRepo.CreateOrUpdate(&database.Permission{ResourceID: mine.ID, UserID: u2.ID, Role: database.Viewer}); err != nil {
		t.Fatalf("grant: %v", err)
	}
	if _, err := svc.GetResources(testutil.UserCtx(u2.ID), &mine.ID); err != nil {
		t.Errorf("granted user listing should succeed: %v", err)
	}

	// Root listing stays scoped to the caller.
	root, err := svc.GetResources(testutil.UserCtx(u2.ID), nil)
	if err != nil {
		t.Fatalf("root listing: %v", err)
	}
	for _, r := range root {
		if r.OwnerID == u1.ID {
			t.Errorf("root listing leaked another user's resource: %+v", r)
		}
	}
}

func TestMoveResourceCycleGuard(t *testing.T) {
	db := testutil.TestDB(t, "filevault_test_folders")
	svc, _ := testService(t, db, t.TempDir())
	u1 := seedUser(t, db, "u1", "u1@example.com")
	ctx := testutil.UserCtx(u1.ID)

	a, err := svc.CreateFolder(ctx, "a", nil)
	if err != nil {
		t.Fatalf("create a: %v", err)
	}
	b, err := svc.CreateFolder(ctx, "b", &a.ID)
	if err != nil {
		t.Fatalf("create b: %v", err)
	}

	if _, err := svc.MoveResource(ctx, a.ID, &a.ID); err == nil || !strings.Contains(err.Error(), "itself") {
		t.Errorf("self-move: expected itself error, got %v", err)
	}
	if _, err := svc.MoveResource(ctx, a.ID, &b.ID); err == nil || !strings.Contains(err.Error(), "descendant") {
		t.Errorf("cycle move: expected descendant error, got %v", err)
	}
	moved, err := svc.MoveResource(ctx, b.ID, nil)
	if err != nil {
		t.Fatalf("move to root should succeed: %v", err)
	}
	if moved.ParentID != nil {
		t.Errorf("expected root parent, got %v", *moved.ParentID)
	}
}

func TestDeleteResourceRecursion(t *testing.T) {
	storage := t.TempDir()
	db := testutil.TestDB(t, "filevault_test_folders")
	svc, fileSvc := testService(t, db, storage)
	u1 := seedUser(t, db, "u1", "u1@example.com")
	ctx := testutil.UserCtx(u1.ID)

	top, err := svc.CreateFolder(ctx, "top", nil)
	if err != nil {
		t.Fatalf("create top: %v", err)
	}
	uploadFile(t, fileSvc, u1.ID, &top.ID, "f1.txt", "11111") // 5 bytes
	sub, err := svc.CreateFolder(ctx, "sub", &top.ID)
	if err != nil {
		t.Fatalf("create sub: %v", err)
	}
	uploadFile(t, fileSvc, u1.ID, &sub.ID, "f2.txt", "22222222") // 8 bytes

	var before database.User
	db.First(&before, u1.ID)
	if before.StorageUsed != 13 || before.DeduplicationStorageUsed != 13 {
		t.Fatalf("counters before delete = %d/%d, want 13/13", before.StorageUsed, before.DeduplicationStorageUsed)
	}

	if err := svc.DeleteResource(ctx, top.ID); err != nil {
		t.Fatalf("delete folder: %v", err)
	}

	for _, id := range []uint{top.ID, sub.ID} {
		var r database.Resource
		if err := db.First(&r, id).Error; err == nil {
			t.Errorf("resource %d should be deleted", id)
		}
	}
	var filesLeft int64
	db.Model(&database.Resource{}).Where("type = ?", database.File).Count(&filesLeft)
	if filesLeft != 0 {
		t.Errorf("contained files should be deleted, %d remain", filesLeft)
	}
	var physicalLeft int64
	db.Model(&database.PhysicalFile{}).Count(&physicalLeft)
	if physicalLeft != 0 {
		t.Errorf("physical files should be garbage-collected, %d remain", physicalLeft)
	}
	var after database.User
	db.First(&after, u1.ID)
	if after.StorageUsed != 0 || after.DeduplicationStorageUsed != 0 {
		t.Errorf("counters after delete = %d/%d, want 0/0", after.StorageUsed, after.DeduplicationStorageUsed)
	}
	entries, err := os.ReadDir(storage)
	if err != nil {
		t.Fatalf("read storage: %v", err)
	}
	for _, e := range entries {
		// Only hash-shard directories may remain, and they must be empty.
		if !e.IsDir() {
			t.Errorf("stray file left in storage: %s", e.Name())
			continue
		}
		inner, err := os.ReadDir(filepath.Join(storage, e.Name()))
		if err != nil {
			t.Fatalf("read shard: %v", err)
		}
		// Shards nest two levels deep; the leaf level must hold no blobs.
		for _, in := range inner {
			leaf, err := os.ReadDir(filepath.Join(storage, e.Name(), in.Name()))
			if err != nil {
				t.Fatalf("read leaf: %v", err)
			}
			if len(leaf) != 0 {
				t.Errorf("blob files left on disk under %s/%s", e.Name(), in.Name())
			}
		}
	}
}

func TestDeleteResourceRejectsForeign(t *testing.T) {
	db := testutil.TestDB(t, "filevault_test_folders")
	svc, _ := testService(t, db, t.TempDir())
	u1 := seedUser(t, db, "u1", "u1@example.com")
	u2 := seedUser(t, db, "u2", "u2@example.com")

	mine, err := svc.CreateFolder(testutil.UserCtx(u1.ID), "mine", nil)
	if err != nil {
		t.Fatalf("create folder: %v", err)
	}
	if err := svc.DeleteResource(testutil.UserCtx(u2.ID), mine.ID); err == nil {
		t.Fatal("delete by non-owner: expected error, got nil")
	}
}

func TestCreateFolderOwnerPermission(t *testing.T) {
	db := testutil.TestDB(t, "filevault_test_folders")
	svc, _ := testService(t, db, t.TempDir())
	u1 := seedUser(t, db, "u1", "u1@example.com")

	f, err := svc.CreateFolder(testutil.UserCtx(u1.ID), "mine", nil)
	if err != nil {
		t.Fatalf("create folder: %v", err)
	}
	var count int64
	db.Model(&database.Permission{}).Where("resource_id = ? AND user_id = ?", f.ID, u1.ID).Count(&count)
	if count != 1 {
		t.Errorf("expected owner permission row, found %d", count)
	}
	if f.User.ID != u1.ID || f.User.Username != "u1" {
		t.Errorf("create response should carry the owner, got %+v", f.User)
	}
}

func TestGetResourceAccess(t *testing.T) {
	db := testutil.TestDB(t, "filevault_test_folders")
	svc, _ := testService(t, db, t.TempDir())
	permRepo := permission.NewRepository(db)
	u1 := seedUser(t, db, "u1", "u1@example.com")
	u2 := seedUser(t, db, "u2", "u2@example.com")

	mine, err := svc.CreateFolder(testutil.UserCtx(u1.ID), "mine", nil)
	if err != nil {
		t.Fatalf("create folder: %v", err)
	}

	if _, err := svc.GetResource(testutil.UserCtx(u2.ID), mine.ID); err == nil {
		t.Error("foreign fetch: expected access denied, got nil")
	}
	if _, err := svc.GetResource(testutil.UserCtx(u1.ID), 99999); err == nil {
		t.Error("missing fetch: expected not found, got nil")
	}
	if err := permRepo.CreateOrUpdate(&database.Permission{ResourceID: mine.ID, UserID: u2.ID, Role: database.Viewer}); err != nil {
		t.Fatalf("grant: %v", err)
	}
	got, err := svc.GetResource(testutil.UserCtx(u2.ID), mine.ID)
	if err != nil {
		t.Fatalf("granted fetch should succeed: %v", err)
	}
	if got.ID != mine.ID || len(got.Tags) != 0 {
		t.Errorf("unexpected resource payload: %+v", got)
	}
}
