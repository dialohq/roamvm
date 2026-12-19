package state

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
)

var checkpointKey = regexp.MustCompile(`^vm/([^/]+)/overlay/[0-9]{20}-([0-9]{20})-[0-9a-f]{64}\.qcow2$`)

func checkpointEpoch(key, vmID string) (int64, error) {
	parts := checkpointKey.FindStringSubmatch(key)
	if parts == nil || parts[1] != vmID {
		return 0, errors.New("invalid checkpoint key")
	}
	return strconv.ParseInt(parts[2], 10, 64)
}

// Prune keeps the committed checkpoint and newer uploads. Epochs never recur,
// so cleanup delayed across a subsequent start cannot delete its checkpoint.
// Call only with a session read from the durable head or returned by its CAS.
func (m Manager) Prune(ctx context.Context, committed Session) error {
	cp := committed.Head.Checkpoint
	if cp == nil {
		return nil
	}
	epoch, err := checkpointEpoch(cp.Key, committed.Head.VMID)
	if err != nil {
		return err
	}
	keys, err := m.Store.List(ctx, "vm/"+committed.Head.VMID+"/overlay/")
	if err != nil {
		return fmt.Errorf("list superseded checkpoints: %w", err)
	}
	for _, key := range keys {
		candidate, err := checkpointEpoch(key, committed.Head.VMID)
		if err != nil || candidate > epoch || key == cp.Key {
			continue
		}
		if err = m.Store.Delete(ctx, key); err != nil {
			return fmt.Errorf("delete superseded checkpoint: %w", err)
		}
	}
	return nil
}

// Retire permanently fences a deleted VM before removing its last recovery object.
// The caller must establish that its UID is absent from the owning cluster.
func (m Manager) Retire(ctx context.Context, id, key string) (Session, error) {
	if _, err := checkpointEpoch(key, id); err != nil {
		return Session{}, err
	}
	s, err := m.Read(ctx, id)
	if err != nil {
		return Session{}, err
	}
	if s.Head.State == "Retired" && s.Head.Checkpoint == nil {
		return s, nil
	}
	if s.Head.Owner != "" || s.Head.Node != "" || s.Head.Checkpoint == nil || s.Head.Checkpoint.Key != key {
		return Session{}, ErrConflict
	}
	switch s.Head.State {
	case "Stopped":
		s.Head.State = "Retiring"
		s, err = m.write(ctx, s.Head, s.ETag)
		if err != nil {
			return Session{}, err
		}
	case "Retiring":
	default:
		return Session{}, ErrConflict
	}
	if err = m.Store.Delete(ctx, key); err != nil && !errors.Is(err, ErrNotFound) {
		return Session{}, err
	}
	s.Head.State = "Retired"
	s.Head.Checkpoint = nil
	return m.write(ctx, s.Head, s.ETag)
}
