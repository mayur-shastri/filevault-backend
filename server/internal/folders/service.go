package folders

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/bhavyajaix/BalkanID-filevault/internal/database"
	"github.com/bhavyajaix/BalkanID-filevault/internal/middleware"
	"github.com/bhavyajaix/BalkanID-filevault/pkg/utils"
)

// permissionChecker is the subset of the permission repository this package
// needs. It is declared here (instead of importing the permission package)
// to avoid a Go import cycle: permission already imports folders.
type permissionChecker interface {
	FindPermission(resourceID, userID uint) (*database.Permission, error)
	CreateOrUpdate(permission *database.Permission) error
}

// fileDeleter is the subset of the file service this package needs for
// recursive folder deletes. Declared here to keep the dependency minimal.
type fileDeleter interface {
	DeleteFile(resourceID uint, userID uint) error
}

type Service interface {
	CreateFolder(ctx context.Context, name string, parentID *uint) (*database.Resource, error)
	GetResources(ctx context.Context, folderID *uint) ([]database.Resource, error)
	GetResource(ctx context.Context, resourceID uint) (*database.Resource, error)
	RenameResource(ctx context.Context, resourceID uint, newName string) (*database.Resource, error)
	MoveResource(ctx context.Context, resourceID uint, newParentID *uint) (*database.Resource, error)
	DeleteResource(ctx context.Context, resourceID uint) error
}

type service struct {
	repo     Repository
	permRepo permissionChecker
	files    fileDeleter
}

func NewService(repo Repository, permRepo permissionChecker, files fileDeleter) Service {
	return &service{repo: repo, permRepo: permRepo, files: files}
}

// Helper to get user ID from context
func getUserIDFromContext(ctx context.Context) (uint, error) {
	userID, ok := ctx.Value(middleware.UserContextKey).(uint)
	if !ok {
		return 0, errors.New("unauthorized")
	}
	return userID, nil
}

// canAccess reports whether the user owns the resource or holds an explicit
// (direct or ancestor-inherited) permission on it.
func (s *service) canAccess(resource *database.Resource, userID uint) bool {
	if resource.OwnerID == userID {
		return true
	}
	_, err := s.permRepo.FindPermission(resource.ID, userID)
	return err == nil
}

func (s *service) CreateFolder(ctx context.Context, name string, parentID *uint) (*database.Resource, error) {
	userID, err := getUserIDFromContext(ctx)
	if err != nil {
		return nil, err
	}

	if parentID != nil {
		parent, err := s.repo.GetByID(*parentID)
		if err != nil || parent.OwnerID != userID || parent.Type != database.Folder {
			return nil, errors.New("access denied or invalid parent folder")
		}
	}
	token, err := utils.GenerateUUIDToken()
	if err != nil {
		return nil, fmt.Errorf("could not generate share token: %w", err)
	}
	folder := &database.Resource{
		Name:       name,
		OwnerID:    userID,
		ParentID:   parentID,
		Type:       database.Folder,
		ShareToken: &token,
	}

	if err := s.repo.Create(folder); err != nil {
		return nil, err
	}

	// Record the owner's access, mirroring file uploads.
	ownerPermission := &database.Permission{
		ResourceID: folder.ID,
		UserID:     userID,
		Role:       database.Editor,
		CreatedAt:  time.Now(),
	}
	if err := s.permRepo.CreateOrUpdate(ownerPermission); err != nil {
		return nil, fmt.Errorf("failed to create owner permission: %w", err)
	}

	// Re-fetch so the response carries preloaded associations.
	return s.repo.GetByID(folder.ID)
}

func (s *service) GetResources(ctx context.Context, folderID *uint) ([]database.Resource, error) {
	userID, err := getUserIDFromContext(ctx)
	if err != nil {
		return nil, err
	}

	if folderID == nil {
		return s.repo.GetRoot(userID)
	}

	folder, err := s.repo.GetByID(*folderID)
	if err != nil {
		return nil, errors.New("folder not found")
	}
	if !s.canAccess(folder, userID) {
		return nil, errors.New("access denied")
	}

	return s.repo.GetChildren(*folderID)
}

// GetResource fetches a single file or folder the user is allowed to see.
func (s *service) GetResource(ctx context.Context, resourceID uint) (*database.Resource, error) {
	userID, err := getUserIDFromContext(ctx)
	if err != nil {
		return nil, err
	}

	resource, err := s.repo.GetByID(resourceID)
	if err != nil {
		return nil, errors.New("resource not found")
	}
	if !s.canAccess(resource, userID) {
		return nil, errors.New("access denied")
	}
	return resource, nil
}

func (s *service) RenameResource(ctx context.Context, resourceID uint, newName string) (*database.Resource, error) {
	userID, err := getUserIDFromContext(ctx)
	if err != nil {
		return nil, err
	}

	resource, err := s.repo.GetByID(resourceID)
	if err != nil {
		return nil, errors.New("resource not found")
	}
	if resource.OwnerID != userID {
		return nil, errors.New("access denied")
	}

	resource.Name = newName
	err = s.repo.Update(resource)
	return resource, err
}

func (s *service) MoveResource(ctx context.Context, resourceID uint, newParentID *uint) (*database.Resource, error) {
	userID, err := getUserIDFromContext(ctx)
	if err != nil {
		return nil, err
	}

	resource, err := s.repo.GetByID(resourceID)
	if err != nil {
		return nil, errors.New("resource not found")
	}
	if resource.OwnerID != userID {
		return nil, errors.New("access denied to the resource you are moving")
	}

	// If moving to a new parent folder, check its validity and permissions.
	if newParentID != nil {
		if *newParentID == resourceID {
			return nil, errors.New("cannot move a folder into itself")
		}
		newParent, err := s.repo.GetByID(*newParentID) // Dereference the pointer here
		if err != nil {
			return nil, errors.New("destination folder not found")
		}
		if newParent.OwnerID != userID {
			return nil, errors.New("access denied to the destination folder")
		}
		if newParent.Type != database.Folder {
			return nil, errors.New("can only move resources into a folder")
		}
		// Reject moves that would create a cycle in the hierarchy.
		isDescendant, err := s.repo.IsDescendant(resourceID, *newParentID)
		if err != nil {
			return nil, fmt.Errorf("failed to validate destination: %w", err)
		}
		if isDescendant {
			return nil, errors.New("cannot move a folder into one of its own descendants")
		}
	}
	// If newParentID is nil, we are moving to the root, so no parent checks are needed.

	resource.ParentID = newParentID // Assign the pointer directly
	if err := s.repo.Update(resource); err != nil {
		return nil, err
	}
	return resource, nil
}

func (s *service) DeleteResource(ctx context.Context, resourceID uint) error {
	userID, err := getUserIDFromContext(ctx)
	if err != nil {
		return err
	}

	resource, err := s.repo.GetByID(resourceID)
	if err != nil {
		return errors.New("resource not found")
	}
	if resource.OwnerID != userID {
		return errors.New("access denied")
	}

	if resource.Type == database.File {
		// Single file: delegate so refcounts and storage stay consistent.
		return s.files.DeleteFile(resourceID, userID)
	}

	// Folders: validate the whole subtree first so a mid-tree failure can
	// never leave a partially deleted folder behind.
	descendants, err := s.collectDescendants(resourceID)
	if err != nil {
		return fmt.Errorf("failed to inspect folder contents: %w", err)
	}
	for i := range descendants {
		if descendants[i].OwnerID != userID {
			return errors.New("access denied: folder contains resources you do not own")
		}
	}

	return s.deleteFolderTree(resourceID, userID)
}

// deleteFolderTree removes a folder bottom-up: files through the file service
// (refcounts, storage counters, disk cleanup), subfolders via recursion.
func (s *service) deleteFolderTree(folderID uint, userID uint) error {
	children, err := s.repo.GetChildren(folderID)
	if err != nil {
		return fmt.Errorf("failed to inspect folder contents: %w", err)
	}
	for i := range children {
		c := &children[i]
		if c.Type == database.File {
			if err := s.files.DeleteFile(c.ID, userID); err != nil {
				return fmt.Errorf("failed to delete file %d: %w", c.ID, err)
			}
		}
	}
	for i := range children {
		if children[i].Type == database.Folder {
			if err := s.deleteFolderTree(children[i].ID, userID); err != nil {
				return err
			}
		}
	}
	return s.repo.Delete(folderID)
}

// collectDescendants returns every resource under folderID (any depth).
func (s *service) collectDescendants(folderID uint) ([]database.Resource, error) {
	var out []database.Resource
	queue := []uint{folderID}
	for len(queue) > 0 {
		current := queue[0]
		queue = queue[1:]
		children, err := s.repo.GetChildren(current)
		if err != nil {
			return nil, err
		}
		for i := range children {
			out = append(out, children[i])
			if children[i].Type == database.Folder {
				queue = append(queue, children[i].ID)
			}
		}
	}
	return out, nil
}
