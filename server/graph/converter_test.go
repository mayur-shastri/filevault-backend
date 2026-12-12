package graph

import (
	"math"
	"testing"

	"github.com/bhavyajaix/BalkanID-filevault/graph/model"
	"github.com/bhavyajaix/BalkanID-filevault/internal/database"
	"gorm.io/gorm"
)

func TestConvertResourceNil(t *testing.T) {
	if _, err := toGqlResource(nil); err == nil {
		t.Fatal("expected error for nil resource, got nil")
	}
}

func TestConvertResourceFileFull(t *testing.T) {
	share := "tok-1"
	parentShare := "tok-parent"
	dbRes := &database.Resource{
		Model:      gorm.Model{ID: 7},
		OwnerID:    3,
		Name:       "a.pdf",
		Type:       database.File,
		IsPublic:   true,
		ShareToken: &share,
		User: database.User{
			Model:                    gorm.Model{ID: 3},
			Username:                 "owner",
			Email:                    "owner@example.com",
			Role:                     "user",
			StorageUsed:              300,
			DeduplicationStorageUsed: 100,
		},
		PhysicalFile: &database.PhysicalFile{
			Model:          gorm.Model{ID: 9},
			SizeBytes:      300,
			MimeType:       "application/pdf",
			ReferenceCount: 3,
		},
		Parent: &database.Resource{
			Model:      gorm.Model{ID: 2},
			OwnerID:    3,
			Name:       "docs",
			Type:       database.Folder,
			ShareToken: &parentShare,
			User: database.User{
				Model:    gorm.Model{ID: 3},
				Username: "owner",
			},
		},
		Tags: []*database.Tag{
			{Model: gorm.Model{ID: 11}, Name: "important"},
		},
		Permissions: []database.Permission{
			{
				ResourceID: 7,
				UserID:     4,
				Role:       database.Viewer,
				User: database.User{
					Model:    gorm.Model{ID: 4},
					Username: "viewer",
					Email:    "viewer@example.com",
				},
			},
		},
	}

	got, err := toGqlResource(dbRes)
	if err != nil {
		t.Fatalf("toGqlResource failed: %v", err)
	}
	file, ok := got.(*model.File)
	if !ok {
		t.Fatalf("expected *model.File, got %T", got)
	}

	if file.ID != "7" || file.Name != "a.pdf" || !file.IsPublic {
		t.Errorf("scalar fields wrong: %+v", file)
	}
	if file.Owner == nil || file.Owner.ID != "3" || file.Owner.Username != "owner" {
		t.Errorf("owner wrong: %+v", file.Owner)
	}
	if file.SizeBytes != 300 || file.MimeType != "application/pdf" {
		t.Errorf("file fields wrong: size=%d mime=%q", file.SizeBytes, file.MimeType)
	}
	if file.ShareToken != "tok-1" {
		t.Errorf("share token wrong: %q", file.ShareToken)
	}

	if len(file.Tags) != 1 || file.Tags[0].ID != "11" || file.Tags[0].Name != "important" {
		t.Errorf("tags wrong: %+v", file.Tags)
	}
	if len(file.Permissions) != 1 {
		t.Fatalf("permissions wrong: %+v", file.Permissions)
	}
	perm := file.Permissions[0]
	if perm.Role != model.RoleViewer || perm.User == nil || perm.User.ID != "4" {
		t.Errorf("permission wrong: %+v", perm)
	}
	if file.Parent == nil || file.Parent.ID != "2" || file.Parent.Name != "docs" {
		t.Errorf("parent wrong: %+v", file.Parent)
	}

	if file.Storage == nil {
		t.Fatal("storage stats must never be nil (schema field is non-null)")
	}
	st := file.Storage
	if st.OriginalSizeBytes != 300 || st.DeduplicatedSizeBytes != 100 || st.SavedBytes != 200 {
		t.Errorf("storage bytes wrong: %+v", st)
	}
	if math.Abs(st.SavedPercentage-200.0/3.0) > 0.001 {
		t.Errorf("storage percentage wrong: %f", st.SavedPercentage)
	}
}

func TestConvertResourceFileNilPhysical(t *testing.T) {
	dbRes := &database.Resource{
		Model:   gorm.Model{ID: 8},
		OwnerID: 3,
		Name:    "broken.bin",
		Type:    database.File,
	}

	got, err := toGqlResource(dbRes)
	if err != nil {
		t.Fatalf("toGqlResource failed: %v", err)
	}
	file := got.(*model.File)
	if file.SizeBytes != 0 || file.MimeType != "" {
		t.Errorf("expected zero file fields, got size=%d mime=%q", file.SizeBytes, file.MimeType)
	}
	if file.Storage == nil {
		t.Fatal("storage stats must never be nil, even without a physical file")
	}
	if file.Storage.OriginalSizeBytes != 0 || file.Storage.SavedPercentage != 0 {
		t.Errorf("expected zero storage stats, got %+v", file.Storage)
	}
	if file.Tags == nil {
		t.Error("tags must be initialized (schema field is non-null)")
	}
}

func TestConvertResourceFolderChildrenMinimal(t *testing.T) {
	dbRes := &database.Resource{
		Model:   gorm.Model{ID: 2},
		OwnerID: 3,
		Name:    "docs",
		Type:    database.Folder,
		Children: []database.Resource{
			{
				Model:   gorm.Model{ID: 7},
				OwnerID: 3,
				Name:    "a.pdf",
				Type:    database.File,
			},
		},
	}

	got, err := toGqlResource(dbRes)
	if err != nil {
		t.Fatalf("toGqlResource failed: %v", err)
	}
	folder := got.(*model.Folder)
	if len(folder.Children) != 1 {
		t.Fatalf("expected 1 child, got %d", len(folder.Children))
	}
	child, ok := folder.Children[0].(*model.File)
	if !ok {
		t.Fatalf("expected child *model.File, got %T", folder.Children[0])
	}
	if child.ID != "7" || child.Name != "a.pdf" {
		t.Errorf("child scalars wrong: %+v", child)
	}
	// Nested levels carry no associations, but non-null lists stay usable.
	if child.Tags == nil || child.Storage == nil {
		t.Errorf("child non-null fields must be initialized: tags=%v storage=%v", child.Tags, child.Storage)
	}
	if folder.Tags == nil || folder.Children == nil {
		t.Error("folder non-null lists must be initialized")
	}
}

func TestConvertResourceUnknownType(t *testing.T) {
	dbRes := &database.Resource{Model: gorm.Model{ID: 1}, Type: "symlink"}
	if _, err := toGqlResource(dbRes); err == nil {
		t.Fatal("expected error for unknown resource type, got nil")
	}
}
