package tag

import (
	"errors"

	"github.com/bhavyajaix/BalkanID-filevault/internal/database"
)

// permissionChecker is the subset of the permission repository this package
// needs. Declared locally to keep the dependency minimal and fakes small.
type permissionChecker interface {
	FindPermission(resourceID, userID uint) (*database.Permission, error)
}

type TagService interface {
	AddTag(resourceID uint, userID uint, tagName string) (*database.Resource, error)
	RemoveTag(resourceID uint, userID uint, tagID uint) (*database.Resource, error)
}

type tagService struct {
	repo     TagRepository
	permRepo permissionChecker
}

// NewTagService creates a new instance of the tag service.
func NewTagService(repo TagRepository, permRepo permissionChecker) TagService {
	return &tagService{repo: repo, permRepo: permRepo}
}

// authorizeWrite allows the resource owner and anyone holding an explicit
// (direct or ancestor-inherited) permission on the resource.
func (s *tagService) authorizeWrite(resource *database.Resource, userID uint) error {
	if resource.OwnerID == userID {
		return nil
	}
	if _, err := s.permRepo.FindPermission(resource.ID, userID); err != nil {
		return errors.New("access denied")
	}
	return nil
}

func (s *tagService) AddTag(resourceID uint, userID uint, tagName string) (*database.Resource, error) {
	// 1. Get the resource
	resource, err := s.repo.FindResourceByID(resourceID)
	if err != nil {
		return nil, err // e.g., resource not found
	}

	// 2. Authorize the caller
	if err := s.authorizeWrite(resource, userID); err != nil {
		return nil, err
	}

	// 3. Find or create the tag
	tag, err := s.repo.FindOrCreateTagByName(tagName)
	if err != nil {
		return nil, err
	}

	// 4. Associate them
	if err := s.repo.AddTagToResource(resource, tag); err != nil {
		return nil, err
	}

	// Refetch so the returned tag list is exactly what is stored. Appending
	// in memory would duplicate the tag: the association call above already
	// updates the loaded slice.
	return s.repo.FindResourceByID(resourceID)
}

func (s *tagService) RemoveTag(resourceID uint, userID uint, tagID uint) (*database.Resource, error) {
	// 1. Get the resource
	resource, err := s.repo.FindResourceByID(resourceID)
	if err != nil {
		return nil, err // e.g., resource not found
	}

	// 2. Authorize the caller
	if err := s.authorizeWrite(resource, userID); err != nil {
		return nil, err
	}

	// 3. Get the tag
	tag, err := s.repo.FindTagByID(tagID)
	if err != nil {
		return nil, err // e.g., tag not found
	}

	// 4. Disassociate them
	if err := s.repo.RemoveTagFromResource(resource, tag); err != nil {
		return nil, err
	}

	// We can refetch the resource to ensure the tag list is accurate
	return s.repo.FindResourceByID(resourceID)
}
