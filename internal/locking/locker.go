package locking

// LockManager defines the interface for project lock management.
type LockManager interface {
	Lock(resource, owner string) error
	Unlock(resource string) error
	UnlockByOwner(prefix, owner string) ([]string, error)
	GetLockOwner(resource string) (string, error)
	Close() error
}
