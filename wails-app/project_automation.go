package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ipadroid/fleetkite/sdk"
	"github.com/ipadroid/fleetkite/sdk/securityaudit"
	"github.com/ipadroid/fleetkite/sdk/store"
)

const desktopWebhookAddress = "127.0.0.1:17879"

type projectAutomationService struct {
	app                  *App
	ctx                  context.Context
	cancel               context.CancelFunc
	store                *store.Store
	start                func(context.Context, int64, bool) (int64, error)
	startWithOpts        func(context.Context, int64, sdk.ExecutionOptions, func(sdk.Progress)) (int64, error)
	runSecurityAudit     func(context.Context, []int64, sdk.SecurityAuditOptions, func(securityaudit.Progress)) (*securityaudit.Report, error)
	notifyClient         *http.Client
	mu                   sync.Mutex
	http                 *http.Server
	activeScheduledTasks map[int64]bool
	wg                   sync.WaitGroup
}

type DesktopProjectAutomation struct {
	store.ProjectAutomation
	WebhookEnabled bool   `json:"webhook_enabled"`
	WebhookURL     string `json:"webhook_url"`
	WebhookError   string `json:"webhook_error,omitempty"`
}

func (a *App) startAutomation(ctx context.Context) {
	runCtx, cancel := context.WithCancel(ctx)
	s := a.sdk.Store()
	now := time.Now()
	if err := s.MigrateLegacyProjectSchedules(now); err != nil {
		log.Printf("migrate legacy project schedules: %v", err)
	}
	if err := s.StartupNormalizeScheduledTasks(now); err != nil {
		log.Printf("normalize scheduled tasks on startup: %v", err)
	}

	service := &projectAutomationService{
		app:    a,
		ctx:    runCtx,
		cancel: cancel,
		store:  s,
		start: func(ctx context.Context, id int64, check bool) (int64, error) {
			return a.sdk.Runner().StartWithOptions(ctx, id, sdk.ExecutionOptions{Queue: true, CheckMode: check},
				func(p sdk.Progress) { a.emitEvent("execution:progress", p) })
		},
		startWithOpts: func(ctx context.Context, id int64, opts sdk.ExecutionOptions, onProgress func(sdk.Progress)) (int64, error) {
			return a.sdk.Runner().StartWithOptions(ctx, id, opts, func(p sdk.Progress) {
				a.emitEvent("execution:progress", p)
				if onProgress != nil {
					onProgress(p)
				}
			})
		},
		runSecurityAudit: func(ctx context.Context, hostIDs []int64, opts sdk.SecurityAuditOptions, onProgress func(securityaudit.Progress)) (*securityaudit.Report, error) {
			return a.sdk.RunSecurityAudit(ctx, hostIDs, opts, func(p securityaudit.Progress) {
				a.emitEvent("security:progress", p)
				if onProgress != nil {
					onProgress(p)
				}
			})
		},
		notifyClient:         newNotificationHTTPClient(),
		activeScheduledTasks: make(map[int64]bool),
	}
	a.automation = service
	go service.schedule()
	if active, err := service.store.HasProjectWebhooks(); err == nil && active {
		if err := service.ensureWebhook(); err != nil {
			log.Printf("start desktop webhook: %v", err)
		}
	}
}

func (a *App) GetProjectAutomation(projectID int64) (DesktopProjectAutomation, error) {
	if a.automation == nil {
		return DesktopProjectAutomation{}, errors.New("desktop automation is unavailable")
	}
	item, err := a.automation.store.GetProjectAutomation(projectID)
	result := DesktopProjectAutomation{ProjectAutomation: item, WebhookEnabled: len(item.HookHash) != 0,
		WebhookURL: fmt.Sprintf("http://%s/webhooks/projects/%d", desktopWebhookAddress, projectID)}
	if err == nil && result.WebhookEnabled {
		if startErr := a.automation.ensureWebhook(); startErr != nil {
			result.WebhookError = startErr.Error()
		}
	}
	return result, err
}

func (a *App) SaveProjectSchedule(projectID, intervalSeconds int64, check bool) error {
	if a.automation == nil {
		return errors.New("desktop automation is unavailable")
	}
	return a.automation.store.SetProjectSchedule(projectID, intervalSeconds, check, time.Now())
}

func (a *App) RotateProjectWebhook(projectID int64) (string, error) {
	if a.automation == nil {
		return "", errors.New("desktop automation is unavailable")
	}
	if err := a.automation.ensureWebhook(); err != nil {
		return "", err
	}
	var secret [32]byte
	if _, err := rand.Read(secret[:]); err != nil {
		return "", err
	}
	token := hex.EncodeToString(secret[:])
	digest := sha256.Sum256([]byte(token))
	if err := a.automation.store.SetProjectWebhook(projectID, digest[:]); err != nil {
		return "", err
	}
	return token, nil
}

func (a *App) DisableProjectWebhook(projectID int64) error {
	if a.automation == nil {
		return errors.New("desktop automation is unavailable")
	}
	return a.automation.store.SetProjectWebhook(projectID, nil)
}

func (s *projectAutomationService) schedule() {
	timer := time.NewTicker(time.Second)
	defer timer.Stop()
	for {
		select {
		case <-s.ctx.Done():
			return
		case now := <-timer.C:
			if err := s.runDue(now); err != nil {
				log.Printf("desktop schedule: %v", err)
			}
			if err := s.runDueScheduledTasks(now); err != nil {
				log.Printf("scheduled tasks tick: %v", err)
			}
		}
	}
}

func (s *projectAutomationService) runDue(now time.Time) error {
	items, err := s.store.DueProjectSchedules(now)
	if err != nil {
		return err
	}
	for _, item := range items {
		if s.ctx.Err() != nil {
			return nil
		}
		claimed, err := s.store.ClaimProjectSchedule(item, now)
		if err != nil {
			return err
		}
		if !claimed {
			continue
		}
		if _, err := s.start(s.ctx, item.ProjectID, item.CheckMode); err != nil {
			if err := s.store.RecordProjectScheduleError(item, now, err.Error(), errors.Is(err, sdk.ErrExecutionQueueFull)); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *projectAutomationService) ensureWebhook() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.http != nil {
		return nil
	}
	if err := s.ctx.Err(); err != nil {
		return err
	}
	listener, err := net.Listen("tcp4", desktopWebhookAddress)
	if err != nil {
		return fmt.Errorf("start local webhook listener: %w", err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /webhooks/projects/{id}", s.webhook)
	server := &http.Server{Handler: mux, ReadHeaderTimeout: 3 * time.Second, ReadTimeout: 6 * time.Second,
		WriteTimeout: 15 * time.Second, IdleTimeout: 15 * time.Second, MaxHeaderBytes: 8192}
	s.http = server
	go func() {
		if err := server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Printf("desktop webhook listener: %v", err)
		}
		s.mu.Lock()
		if s.http == server {
			s.http = nil
		}
		s.mu.Unlock()
	}()
	return nil
}

func (s *projectAutomationService) webhook(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Host != desktopWebhookAddress || r.ContentLength != 0 {
		http.Error(w, "expected an empty request to the local webhook address", http.StatusBadRequest)
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	token, found := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if err != nil || !found || len(token) != 64 {
		http.Error(w, "invalid webhook authorization", http.StatusUnauthorized)
		return
	}
	item, err := s.store.GetProjectAutomation(id)
	digest := sha256.Sum256([]byte(token))
	if err != nil || subtle.ConstantTimeCompare(item.HookHash, digest[:]) != 1 {
		http.Error(w, "invalid webhook authorization", http.StatusUnauthorized)
		return
	}
	var execID int64
	if s.startWithOpts != nil {
		execID, err = s.startWithOpts(s.ctx, id, sdk.ExecutionOptions{
			Queue:         true,
			CheckMode:     item.CheckMode,
			TriggerSource: "webhook",
		}, nil)
	} else {
		execID, err = s.start(s.ctx, id, item.CheckMode)
	}
	if errors.Is(err, sdk.ErrExecutionQueueFull) {
		w.Header().Set("Retry-After", "10")
		http.Error(w, "desktop queue is full", http.StatusTooManyRequests)
		return
	}
	if err != nil {
		http.Error(w, "could not queue the configured project", http.StatusConflict)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusAccepted)
	_ = json.NewEncoder(w).Encode(map[string]int64{"execution_id": execID})
}

func (s *projectAutomationService) close() {
	s.cancel()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.http != nil {
		_ = s.http.Close()
	}
}
