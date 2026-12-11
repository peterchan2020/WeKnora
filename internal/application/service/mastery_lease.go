package service

/*
The lease a turn holds on its mastery path.

Ported from DeepTutor (https://github.com/HKUDS/DeepTutor), commit a3bbcc70b
(v1.7.5): deeptutor/learning/storage.py (acquire_path_lease,
release_leases_for_turn) and the use deeptutor/services/session/turns/
learning_adapter.py makes of them (_acquire_mastery_path_lease, and the
release in the turn's finally). One turn at a time works on a path: the
holder is named by its session and its turn, the same turn may take it
again, and it is released when the turn ends however it ended.

Copyright The DeepTutor Authors (HKUDS)
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//	http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.
*/

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/Tencent/WeKnora/internal/logger"
)

// ErrMasteryPathBusy is a turn asked onto a path another conversation's turn
// is already working on.
var ErrMasteryPathBusy = errors.New("mastery path is already active in another conversation")

// MasteryPathBusyError is the turn's answer when the path it is on is being
// worked on elsewhere. Its text is what the learner reads.
type MasteryPathBusyError struct {
	PathID string
	// Holder is the session whose turn holds the path.
	Holder string
}

func (e *MasteryPathBusyError) Error() string {
	return ErrMasteryPathBusy.Error() +
		". Wait for that turn to finish, then send the message again."
}

func (e *MasteryPathBusyError) Unwrap() error { return ErrMasteryPathBusy }

// masteryPathLease is one path held by one turn of one session.
type masteryPathLease struct {
	sessionID  string
	turnID     string
	acquiredAt time.Time
}

// masteryPathLeases is which turn holds each path. Kept in this process: a
// lease lives as long as a turn, and a process that restarts has no turns.
// One deployed over several processes keeps one table each, so it excludes
// turns of its own.
type masteryPathLeases struct {
	mu   sync.Mutex
	held map[string]masteryPathLease
	now  func() time.Time
	// maxAge is how long a lease may outlive its turn: no turn runs that long,
	// and one that died without releasing cannot hold the path for good.
	maxAge time.Duration
}

// masteryLeaseMaxAge is longer than any turn — a route design waits three
// minutes, an approval waits as long as the learner — and short enough that a
// lease nobody releases is gone before the learner comes back to the path.
const masteryLeaseMaxAge = 2 * time.Hour

// masteryLeaseTable is the table every mastery service of this process
// shares, as the turns it leases share the paths.
var masteryLeaseTable = &masteryPathLeases{now: time.Now, maxAge: masteryLeaseMaxAge}

func newMasteryPathLeases(now func() time.Time) *masteryPathLeases {
	return &masteryPathLeases{now: now, maxAge: masteryLeaseMaxAge}
}

// leaseTable is the one this service keeps leases in; a service built without
// one keeps them with every other.
func (s *masteryService) leaseTable() *masteryPathLeases {
	if s.leases != nil {
		return s.leases
	}
	return masteryLeaseTable
}

// acquire gives the turn the path, and returns what releases it. Another
// turn's live lease refuses the ask: the caller is told which session holds
// the path. The turn that already holds it takes it again, as upstream's
// acquire does for a turn of the same id.
func (l *masteryPathLeases) acquire(pathID, sessionID, turnID string,
) (release func(), holder masteryPathLease, busy bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	if current, held := l.held[pathID]; held && current.turnID != turnID {
		if now.Sub(current.acquiredAt) < l.maxAge {
			return nil, current, true
		}
		// Past its age the lease is nobody's: the turn that took it is long
		// gone, and never released it.
		delete(l.held, pathID)
	}
	if l.held == nil {
		l.held = map[string]masteryPathLease{}
	}
	l.held[pathID] = masteryPathLease{sessionID: sessionID, turnID: turnID, acquiredAt: now}
	var once sync.Once
	return func() { once.Do(func() { l.release(pathID, turnID) }) }, masteryPathLease{}, false
}

// release gives the path up, for that turn alone: a release that arrives
// after another turn took the path leaves that turn's lease standing.
func (l *masteryPathLeases) release(pathID, turnID string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if current, held := l.held[pathID]; held && current.turnID == turnID {
		delete(l.held, pathID)
	}
}

// HoldTurnPath takes the turn's lease on the path its session is bound to. It
// is taken before anything else of the turn touches the path, as upstream
// takes it before the card answer is committed, and what releases it is
// called when the turn ends however it ended.
func (s *masteryService) HoldTurnPath(ctx context.Context, tenantID uint64, sessionID, turnID string,
) (func(), error) {
	binding, err := s.paths.GetSessionBinding(ctx, tenantID, sessionID)
	if err != nil {
		return nil, err
	}
	if binding == nil || strings.TrimSpace(binding.PathID) == "" {
		return nil, nil
	}
	release, holder, busy := s.leaseTable().acquire(binding.PathID, sessionID, turnID)
	if busy {
		logger.Warnf(ctx, "[Mastery] path %s is held by session %s (turn %s); session %s (turn %s) "+
			"is refused", binding.PathID, holder.sessionID, holder.turnID, sessionID, turnID)
		return nil, &MasteryPathBusyError{PathID: binding.PathID, Holder: holder.sessionID}
	}
	return release, nil
}
