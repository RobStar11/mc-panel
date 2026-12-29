package servers

import "sort"

const maxRetainedOperations = 256

const reservationMarker int64 = -1

// Operation types returned for server mutations.
const (
	OperationCreate  = "create"
	OperationDelete  = "delete"
	OperationStart   = "start"
	OperationStop    = "stop"
	OperationRestart = "restart"
)

// Operation phases visible to the UI while polling.
const (
	PhaseQueued            = "queued"
	PhasePullingImage      = "pulling_image"
	PhaseEnsuringNetwork   = "ensuring_network"
	PhaseCreatingVolume    = "creating_volume"
	PhaseCreatingContainer = "creating_container"
	PhaseStarting          = "starting"
	PhaseStopping          = "stopping"
	PhaseRemovingContainer = "removing_container"
	PhaseRemovingVolume    = "removing_volume"
	PhaseDone              = "done"
	PhaseFailed            = "failed"
)

// Operation is the observable state of an asynchronous server mutation.
type Operation struct {
	ID       int64  `json:"id"`
	Type     string `json:"type"`
	ServerID int64  `json:"serverId"`
	Phase    string `json:"phase"`
	Error    string `json:"error,omitempty"`
}

func (s *Service) reserveServer(serverID int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, busy := s.active[serverID]; busy {
		return ErrOperationInProgress
	}
	s.active[serverID] = reservationMarker
	return nil
}

func (s *Service) releaseServer(serverID int64) {
	s.mu.Lock()
	if s.active[serverID] == reservationMarker {
		delete(s.active, serverID)
	}
	s.mu.Unlock()
}

func (s *Service) startReservedOperation(serverID int64, opType string) Operation {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.nextOpID++
	op := Operation{
		ID:       s.nextOpID,
		Type:     opType,
		ServerID: serverID,
		Phase:    PhaseQueued,
	}
	s.ops[op.ID] = op
	s.active[serverID] = op.ID
	s.pruneOperationsLocked()
	return op
}

func (s *Service) pruneOperationsLocked() {
	if len(s.ops) <= maxRetainedOperations {
		return
	}
	terminal := make([]int64, 0, len(s.ops))
	for id, op := range s.ops {
		if op.Phase == PhaseDone || op.Phase == PhaseFailed {
			terminal = append(terminal, id)
		}
	}
	sort.Slice(terminal, func(i, j int) bool { return terminal[i] < terminal[j] })
	for _, id := range terminal {
		if len(s.ops) <= maxRetainedOperations {
			break
		}
		delete(s.ops, id)
	}
}

// GetOperation returns the current state of an operation.
func (s *Service) GetOperation(id int64) (Operation, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	op, ok := s.ops[id]
	if !ok {
		return Operation{}, ErrOperationNotFound
	}
	return op, nil
}

func (s *Service) setPhase(id int64, phase string) {
	s.mu.Lock()
	if op, ok := s.ops[id]; ok {
		op.Phase = phase
		s.ops[id] = op
	}
	s.mu.Unlock()
}

func (s *Service) completeOperation(id int64, serverID int64, err error) {
	phase := PhaseDone
	code := ""
	if err != nil {
		phase = PhaseFailed
		code = ErrorCode(err)
		if s.logger != nil {
			s.logger.Warn("server operation failed",
				"operation_id", id,
				"server_id", serverID,
				"error_code", code,
				"error", err,
			)
		}
	}
	s.mu.Lock()
	if op, ok := s.ops[id]; ok {
		op.Phase = phase
		op.Error = code
		s.ops[id] = op
	}
	if s.active[serverID] == id {
		delete(s.active, serverID)
	}
	s.mu.Unlock()
	if s.refresher != nil {
		s.refresher.RequestRefresh()
	}
}
