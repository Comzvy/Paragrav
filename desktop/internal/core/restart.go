package core

import (
	"context"
	"fmt"
	"time"

	"paragrav-desktop/internal/contracts"
)

const (
	defaultMaxAutoRestarts = 3
	defaultAutoRestartBase = 1 * time.Second
	defaultAutoRestartMax  = 30 * time.Second
	defaultSustainedReady  = 60 * time.Second
	autoRestartStartBudget = 30 * time.Second
)

func autoRestartDelay(attempt int, base, max time.Duration) time.Duration {
	if attempt < 1 {
		attempt = 1
	}
	if base <= 0 {
		base = defaultAutoRestartBase
	}
	if max <= 0 {
		max = defaultAutoRestartMax
	}
	shift := attempt - 1
	if shift > 5 {
		shift = 5
	}
	delay := base << shift
	if delay > max {
		return max
	}
	return delay
}

func (s *Supervisor) failLaunchLocked(reason, binPath, binVersion string) {
	s.stateMu.RLock()
	recovery := s.recoveryStart
	s.stateMu.RUnlock()
	if recovery {
		s.markRecoveryStartFailed(reason, binPath, binVersion)
		return
	}
	s.enterStandaloneLocked(reason, binPath, binVersion)
}

func (s *Supervisor) markRecoveryStartFailed(reason, binPath, binVersion string) {
	s.logs.Append("WARN", fmt.Sprintf("core recovery start failed: %s", reason))
	s.stateMu.Lock()
	s.proc = nil
	s.mode = contracts.CoreModeReal
	s.running = false
	s.ready = false
	s.pid = 0
	s.backendBaseURL = ""
	s.upstreamHTTPS = false
	s.binaryPath = binPath
	s.binaryVersion = binVersion
	s.lastError = reason
	s.recoveryStart = false
	s.stateMu.Unlock()
}

func (s *Supervisor) markIntentionalStop() {
	s.stateMu.Lock()
	s.intentionalStop = true
	s.restartGen++
	s.restarting = false
	s.restartLoopRunning = false
	s.recoveryStart = false
	if s.restartCancel != nil {
		s.restartCancel()
		s.restartCancel = nil
	}
	if s.restartStopCh != nil {
		close(s.restartStopCh)
		s.restartStopCh = nil
	}
	s.stateMu.Unlock()
}

func (s *Supervisor) resetAutoRestartBudget() {
	s.stateMu.Lock()
	s.autoRestartCount = 0
	s.restartAttempt = 0
	s.recoveryExhausted = false
	s.stateMu.Unlock()
}

func (s *Supervisor) noteUnexpectedExit() {
	s.stateMu.Lock()
	if s.restartLoopRunning || s.intentionalStop || s.holdAutoRestart || !s.autoRestart || !s.everReady {
		s.stateMu.Unlock()
		return
	}
	if s.recoveryExhausted {
		s.stateMu.Unlock()
		return
	}
	s.restartLoopRunning = true
	s.restarting = true
	gen := s.restartGen
	s.stateMu.Unlock()
	s.logs.Append("WARN", "core process exited unexpectedly; scheduling automatic restart")
	go s.runAutoRestartLoop(gen)
}

func (s *Supervisor) runAutoRestartLoop(gen uint64) {
	defer func() {
		s.stateMu.Lock()
		if s.restartGen == gen {
			s.restartLoopRunning = false
			if s.IsReadyLocked() {
				s.restarting = false
			}
		}
		s.stateMu.Unlock()
	}()

	shutdownCtx, cancelShutdown := context.WithCancel(context.Background())
	s.stateMu.Lock()
	if s.restartCancel != nil {
		s.restartCancel()
	}
	s.restartCancel = cancelShutdown
	s.stateMu.Unlock()
	defer cancelShutdown()

	for {
		s.stateMu.Lock()
		if s.restartGen != gen || s.intentionalStop || s.holdAutoRestart || !s.autoRestart {
			s.restarting = false
			s.stateMu.Unlock()
			return
		}
		if s.ready && s.running && s.proc != nil && !s.proc.isExited() {
			s.restarting = false
			s.stateMu.Unlock()
			return
		}
		if s.autoRestartCount >= s.opts.MaxAutoRestarts {
			s.restarting = false
			s.recoveryExhausted = true
			s.lastError = fmt.Sprintf("core stopped and automatic restart failed after %d attempts", s.opts.MaxAutoRestarts)
			s.stateMu.Unlock()
			s.logs.Append("ERROR", s.Status().LastError)
			return
		}
		s.autoRestartCount++
		s.restartAttempt = s.autoRestartCount
		attempt := s.autoRestartCount
		delay := autoRestartDelay(attempt, s.opts.AutoRestartBase, s.opts.AutoRestartMax)
		s.restarting = true
		s.stateMu.Unlock()

		s.logs.Append("INFO", fmt.Sprintf("automatic core restart attempt %d/%d in %s", attempt, s.opts.MaxAutoRestarts, delay))
		timer := time.NewTimer(delay)
		select {
		case <-shutdownCtx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}

		s.stateMu.RLock()
		cancelled := s.restartGen != gen || s.intentionalStop || s.holdAutoRestart || !s.autoRestart
		s.stateMu.RUnlock()
		if cancelled {
			return
		}

		ctx, cancel := context.WithTimeout(shutdownCtx, autoRestartStartBudget)
		_ = s.startWithMode(ctx, true)
		cancel()

		if s.IsReady() {
			s.logs.Append("INFO", fmt.Sprintf("automatic core restart succeeded on attempt %d", attempt))
			return
		}
	}
}

func (s *Supervisor) IsReadyLocked() bool {
	return s.ready && s.running && s.proc != nil && !s.proc.isExited()
}

func (s *Supervisor) stopChForGen(gen uint64) <-chan struct{} {
	s.stateMu.Lock()
	defer s.stateMu.Unlock()
	if s.restartGen != gen || s.intentionalStop {
		ch := make(chan struct{})
		close(ch)
		return ch
	}
	if s.restartStopCh == nil {
		s.restartStopCh = make(chan struct{})
	}
	return s.restartStopCh
}

func (s *Supervisor) scheduleBudgetRefill() {
	s.stateMu.RLock()
	readyAt := s.readyAt
	pid := s.pid
	wait := s.opts.SustainedReady
	gen := s.restartGen
	s.stateMu.RUnlock()
	if wait <= 0 {
		wait = defaultSustainedReady
	}
	go func() {
		timer := time.NewTimer(wait)
		defer timer.Stop()
		select {
		case <-timer.C:
		case <-s.stopChForGen(gen):
			return
		}
		s.stateMu.Lock()
		defer s.stateMu.Unlock()
		if s.ready && s.running && s.pid == pid && s.readyAt.Equal(readyAt) {
			s.autoRestartCount = 0
			s.restartAttempt = 0
		}
	}()
}
