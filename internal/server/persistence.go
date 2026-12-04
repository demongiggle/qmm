package server

import "time"

// persistenceFiles is the disk boundary used by startup and the worker.
type persistenceFiles struct {
	loadConfig   func(string) (settingsState, *configWarning)
	writeConfig  func(string, *settingsState) error
	loadLayouts  func(string) ([]savedLayout, *configWarning, bool)
	writeLayouts func(string, []savedLayout) error
	logWarning   func(string, configWarning)
}

func defaultPersistenceFiles() persistenceFiles {
	return persistenceFiles{
		loadConfig: loadConfig, writeConfig: writeConfig,
		loadLayouts: loadLayouts, writeLayouts: writeLayouts, logWarning: logConfigWarning,
	}
}

func (s *Server) files() persistenceFiles {
	if s.cfg.persistenceFiles != nil {
		return *s.cfg.persistenceFiles
	}
	return defaultPersistenceFiles()
}

// The event loop prepares a job from its current state, the worker performs
// disk I/O, and the loop applies the result before preparing the next job.
type persistenceWork func() func()
type persistenceJob func() persistenceWork

type persistenceQueue struct {
	work    chan persistenceWork
	results chan func()
	stop    chan struct{}

	jobs []persistenceJob
	busy bool
}

func newPersistenceQueue() *persistenceQueue {
	p := &persistenceQueue{
		work: make(chan persistenceWork, 1), results: make(chan func()), stop: make(chan struct{}),
	}
	go p.run()
	return p
}

func (p *persistenceQueue) run() {
	for {
		select {
		case <-p.stop:
			return
		case work := <-p.work:
			result := work()
			select {
			case <-p.stop:
				return
			case p.results <- result:
			}
		}
	}
}

func (s *Server) queuePersistence(job persistenceJob) {
	if s.persistence == nil {
		// Startup and isolated server state tests run without an event loop.
		apply := job()()
		apply()
		return
	}
	p := s.persistence
	p.jobs = append(p.jobs, job)
	p.startNext()
}

func (p *persistenceQueue) startNext() {
	if p.busy || len(p.jobs) == 0 {
		return
	}
	job := p.jobs[0]
	p.jobs[0] = nil
	p.jobs = p.jobs[1:]
	p.busy = true
	p.work <- job()
}

func (p *persistenceQueue) complete(apply func()) {
	apply()
	p.busy = false
	p.startNext()
}

// drain gives queued saves time to finish on ordinary shutdown, while a
// blocked filesystem cannot indefinitely hold up daemon exit.
func (p *persistenceQueue) drain() {
	defer close(p.stop)
	timer := time.NewTimer(2 * time.Second)
	defer timer.Stop()
	for p.busy {
		select {
		case apply := <-p.results:
			p.complete(apply)
		case <-timer.C:
			return
		}
	}
}

func (s *Server) clientAttached(c *clientConn) bool {
	select {
	case <-s.stopping:
		return false
	default:
		_, attached := s.clients[c]
		return attached
	}
}
