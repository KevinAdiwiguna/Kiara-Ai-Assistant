package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/ipc"
	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/llm"
	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/memory"
	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/tools"
)

const (
	defaultBackgroundMaxJobs  = 2
	defaultBackgroundTimeout  = 10 * time.Minute
	defaultBackgroundTools    = "shell_exec,linux_exec"
	backgroundHistoryLimit    = 100
	backgroundStatusQueued    = "queued"
	backgroundStatusRunning   = "running"
	backgroundStatusCompleted = "completed"
	backgroundStatusFailed    = "failed"
	backgroundStatusCancelled = "cancelled"
)

type backgroundJob struct {
	id        string
	sessionID string

	mu        sync.Mutex
	event     ipc.BackgroundTaskEvent
	options   tools.ExecuteOptions
	cancel    context.CancelFunc
	terminal  bool
	delivered bool
}

type backgroundState struct {
	mu      sync.Mutex
	jobs    map[string]*backgroundJob
	order   []string
	seq     atomic.Uint64
	sem     chan struct{}
	baseCtx context.Context
	cancel  context.CancelFunc
	wg      sync.WaitGroup
}

func newBackgroundState() *backgroundState {
	baseCtx, cancel := context.WithCancel(context.Background())
	return &backgroundState{
		jobs:    make(map[string]*backgroundJob),
		sem:     make(chan struct{}, configuredBackgroundMaxJobs()),
		baseCtx: baseCtx,
		cancel:  cancel,
	}
}

func configuredBackgroundTools() map[string]bool {
	raw, ok := os.LookupEnv("AGENT_BACKGROUND_TOOLS")
	if !ok || strings.TrimSpace(raw) == "" {
		raw = defaultBackgroundTools
	}
	cleaned := strings.ToLower(strings.TrimSpace(raw))
	if cleaned == "none" || cleaned == "off" || cleaned == "-" || cleaned == "false" {
		return map[string]bool{}
	}
	result := make(map[string]bool)
	for _, item := range strings.FieldsFunc(raw, func(char rune) bool {
		return char == ',' || char == ' ' || char == '\t' || char == ';' || char == '\n'
	}) {
		name := strings.ToLower(strings.TrimSpace(item))
		if name != "" {
			result[name] = true
		}
	}
	return result
}

func isBackgroundTool(name string) bool {
	return configuredBackgroundTools()[strings.ToLower(strings.TrimSpace(name))]
}

func backgroundRequested(rawArguments string) bool {
	var arguments struct {
		Background bool `json:"background"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(rawArguments)), &arguments); err != nil {
		return false
	}
	return arguments.Background
}

func shouldRunInBackground(name, rawArguments string) bool {
	return isBackgroundTool(name) && backgroundRequested(rawArguments)
}

func resolveRequestOrigin(raw, sessionID string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "voice":
		return "voice"
	case "text":
		return "text"
	}
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(sessionID)), "voice:") {
		return "voice"
	}
	return "text"
}

func backgroundToolNames() []string {
	tools := configuredBackgroundTools()
	names := make([]string, 0, len(tools))
	for name := range tools {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func configuredBackgroundMaxJobs() int {
	raw := strings.TrimSpace(os.Getenv("AGENT_BACKGROUND_MAX_JOBS"))
	if raw == "" {
		return defaultBackgroundMaxJobs
	}
	parsed, err := strconv.Atoi(raw)
	if err != nil || parsed < 1 {
		return defaultBackgroundMaxJobs
	}
	return parsed
}

func configuredBackgroundTimeout() time.Duration {
	raw := strings.TrimSpace(os.Getenv("AGENT_BACKGROUND_TIMEOUT_MS"))
	if raw == "" {
		return defaultBackgroundTimeout
	}
	parsed, err := strconv.Atoi(raw)
	if err != nil || parsed < 1 {
		return defaultBackgroundTimeout
	}
	return time.Duration(parsed) * time.Millisecond
}

func (s *Service) startBackgroundTool(session memory.Session, request ipc.ChatRequest, call llm.ToolCall, guest bool) string {
	if guest && !guestAllowedTools[call.Function.Name] {
		log.Printf("daemon: tool guest ditolak session=%s tool=%s", session.ID, call.Function.Name)
		return "tool ditolak: Guest tidak memiliki izin mengakses tool sistem."
	}
	options := buildToolExecuteOptions(session, request, guest)
	now := time.Now().UTC().Format(time.RFC3339Nano)
	jobID := fmt.Sprintf("bg-%d-%d", time.Now().UnixNano(), s.background.seq.Add(1))
	event := ipc.BackgroundTaskEvent{
		JobID:     jobID,
		SessionID: session.ID,
		Status:    backgroundStatusQueued,
		Tool:      call.Function.Name,
		Arguments: truncateToolHistory(call.Function.Arguments),
		UserID:    strings.TrimSpace(request.UserID),
		UserName:  strings.TrimSpace(request.UserName),
		IsOwner:   options.IsOwner,
		StartedAt: now,
		Origin:    resolveRequestOrigin(request.Origin, session.ID),
	}
	if request.DiscordContext != nil {
		event.GuildID = strings.TrimSpace(request.DiscordContext.GuildID)
		event.TextChannelID = strings.TrimSpace(request.DiscordContext.ChannelID)
		event.VoiceChannelID = strings.TrimSpace(request.DiscordContext.UserVoiceChannelID)
	}
	jobCtx, cancel := context.WithTimeout(s.background.baseCtx, configuredBackgroundTimeout())
	job := &backgroundJob{
		id:        jobID,
		sessionID: session.ID,
		event:     event,
		options:   options,
		cancel:    cancel,
	}

	s.background.mu.Lock()
	s.background.jobs[jobID] = job
	s.background.order = append(s.background.order, jobID)
	s.background.pruneLocked()
	s.background.mu.Unlock()

	s.broadcast(ipc.TypeBackgroundTask, event)
	s.background.wg.Add(1)
	go func() {
		defer s.background.wg.Done()
		defer cancel()

		select {
		case s.background.sem <- struct{}{}:
			defer func() { <-s.background.sem }()
		case <-jobCtx.Done():
			s.finishBackgroundFromContext(job, jobCtx, "")
			return
		}

		if !s.markBackgroundRunning(job) {
			return
		}
		output, err := s.registry.ExecuteIn(tools.WithBackgroundExecution(jobCtx), call.Function.Name, call.Function.Arguments, options)
		// Beberapa tool (mis. shell_exec) mengembalikan output timeout sendiri
		// dengan error nil. Context job tetap sumber kebenaran untuk timeout/cancel.
		if jobCtx.Err() != nil {
			s.finishBackgroundFromContext(job, jobCtx, output)
			return
		}
		if err != nil {
			s.finishBackgroundJob(job, backgroundStatusFailed, truncateToolHistory(output), err.Error())
			return
		}
		s.finishBackgroundJob(job, backgroundStatusCompleted, truncateToolHistory(output), "")
	}()

	return backgroundJobAcceptedOutput(event)
}

func backgroundJobAcceptedOutput(event ipc.BackgroundTaskEvent) string {
	payload, err := json.Marshal(map[string]any{
		"job_id":  event.JobID,
		"status":  backgroundStatusQueued,
		"tool":    event.Tool,
		"message": "Tugas berjalan di background. Jangan menunggu di giliran ini; ack singkat cukup sekali, hasil dikirim otomatis.",
		"origin":  event.Origin,
	})
	if err != nil {
		return fmt.Sprintf(`{"job_id":%q,"status":%q}`, event.JobID, backgroundStatusQueued)
	}
	return string(payload)
}

func (s *Service) finishBackgroundFromContext(job *backgroundJob, ctx context.Context, output string) {
	truncated := truncateToolHistory(output)
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		s.finishBackgroundJob(job, backgroundStatusFailed, truncated, backgroundContextReason(ctx))
		return
	}
	s.finishBackgroundJob(job, backgroundStatusCancelled, truncated, backgroundContextReason(ctx))
}

func backgroundContextReason(ctx context.Context) string {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return "timeout: batas waktu tugas background terlampaui"
	}
	if ctx.Err() != nil {
		return "dibatalkan"
	}
	return ""
}

func (s *Service) markBackgroundRunning(job *backgroundJob) bool {
	job.mu.Lock()
	if job.terminal {
		job.mu.Unlock()
		return false
	}
	job.event.Status = backgroundStatusRunning
	event := job.event
	job.mu.Unlock()
	s.broadcast(ipc.TypeBackgroundTask, event)
	return true
}

func (s *Service) finishBackgroundJob(job *backgroundJob, status, output, errText string) bool {
	job.mu.Lock()
	if job.terminal {
		job.mu.Unlock()
		return false
	}
	job.terminal = true
	job.event.Status = status
	job.event.Output = output
	job.event.Error = errText
	job.event.FinishedAt = time.Now().UTC().Format(time.RFC3339Nano)
	event := job.event
	cancel := job.cancel
	job.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if status == backgroundStatusFailed {
		log.Printf("daemon: background job gagal job=%s session=%s tool=%s error=%s", job.id, job.sessionID, event.Tool, errText)
	} else {
		log.Printf("daemon: background job %s job=%s session=%s tool=%s", status, job.id, job.sessionID, event.Tool)
	}
	s.broadcast(ipc.TypeBackgroundTask, event)
	return true
}

func (s *Service) cancelBackgroundTasks(request ipc.BackgroundCancelRequest) ipc.BackgroundCancelResult {
	jobID := strings.TrimSpace(request.JobID)
	sessionID := strings.TrimSpace(request.SessionID)
	origin := strings.ToLower(strings.TrimSpace(request.Origin))
	result := ipc.BackgroundCancelResult{}
	if jobID == "" && sessionID == "" {
		return result
	}
	var targets []*backgroundJob
	s.background.mu.Lock()
	for _, job := range s.background.jobs {
		if jobID != "" {
			if job.id == jobID {
				targets = append(targets, job)
			}
			continue
		}
		if job.sessionID != sessionID {
			continue
		}
		if origin != "" && strings.ToLower(strings.TrimSpace(job.event.Origin)) != origin {
			continue
		}
		targets = append(targets, job)
	}
	s.background.mu.Unlock()

	for _, job := range targets {
		reason := "dibatalkan"
		if s.finishBackgroundJob(job, backgroundStatusCancelled, "", reason) {
			result.Cancelled++
			result.JobIDs = append(result.JobIDs, job.id)
		}
	}
	return result
}

func (s *Service) ackBackgroundTasks(request ipc.BackgroundAckRequest) ipc.BackgroundAckResult {
	result := ipc.BackgroundAckResult{}
	if len(request.JobIDs) == 0 {
		return result
	}
	s.background.mu.Lock()
	defer s.background.mu.Unlock()
	for _, rawID := range request.JobIDs {
		id := strings.TrimSpace(rawID)
		if id == "" {
			continue
		}
		job := s.background.jobs[id]
		if job == nil {
			continue
		}
		job.mu.Lock()
		if !job.delivered {
			job.delivered = true
			result.Acknowledged++
		}
		job.mu.Unlock()
	}
	return result
}

func (s *Service) listBackgroundTasks(request ipc.BackgroundListRequest) ipc.BackgroundList {
	sessionID := strings.TrimSpace(request.SessionID)
	s.background.mu.Lock()
	jobs := make([]*backgroundJob, 0, len(s.background.order))
	for index := len(s.background.order) - 1; index >= 0; index-- {
		job := s.background.jobs[s.background.order[index]]
		if job == nil {
			continue
		}
		if sessionID != "" && job.sessionID != sessionID {
			continue
		}
		jobs = append(jobs, job)
	}
	s.background.mu.Unlock()

	events := make([]ipc.BackgroundTaskEvent, 0, len(jobs))
	for _, job := range jobs {
		job.mu.Lock()
		event := job.event
		terminal := job.terminal
		delivered := job.delivered
		job.mu.Unlock()
		if request.ActiveOnly && terminal {
			continue
		}
		if request.UndeliveredOnly && (!terminal || delivered) {
			continue
		}
		events = append(events, event)
	}
	return ipc.BackgroundList{Jobs: events}
}

func (b *backgroundState) pruneLocked() {
	for len(b.order) > backgroundHistoryLimit {
		removed := false
		for index, id := range b.order {
			job := b.jobs[id]
			if job == nil {
				b.order = append(b.order[:index], b.order[index+1:]...)
				removed = true
				break
			}
			job.mu.Lock()
			terminal := job.terminal
			job.mu.Unlock()
			if terminal {
				delete(b.jobs, id)
				b.order = append(b.order[:index], b.order[index+1:]...)
				removed = true
				break
			}
		}
		if !removed {
			return
		}
	}
}

func (b *backgroundState) close() {
	b.cancel()
	b.mu.Lock()
	targets := make([]*backgroundJob, 0, len(b.jobs))
	for _, job := range b.jobs {
		targets = append(targets, job)
	}
	b.mu.Unlock()
	for _, job := range targets {
		job.mu.Lock()
		cancel := job.cancel
		job.mu.Unlock()
		if cancel != nil {
			cancel()
		}
	}
	b.wg.Wait()
}

func (s *Service) backgroundStatus(ctx context.Context, request tools.BackgroundStatusRequest) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	limit := request.Limit
	if limit <= 0 {
		limit = 8
	}
	list := s.listBackgroundTasks(ipc.BackgroundListRequest{SessionID: request.SessionID})
	if len(list.Jobs) == 0 {
		return "Tidak ada tugas background untuk sesi ini.", nil
	}
	var builder strings.Builder
	builder.WriteString("Status tugas background terbaru:")
	count := 0
	for _, job := range list.Jobs {
		if count >= limit {
			break
		}
		count++
		fmt.Fprintf(&builder, "\n- %s [%s] tool=%s", job.JobID, job.Status, job.Tool)
		if job.StartedAt != "" {
			fmt.Fprintf(&builder, " mulai=%s", job.StartedAt)
		}
		if job.FinishedAt != "" {
			fmt.Fprintf(&builder, " selesai=%s", job.FinishedAt)
		}
		if args := strings.TrimSpace(job.Arguments); args != "" {
			fmt.Fprintf(&builder, "\n  argumen: %s", capRunes(args, 220))
		}
		if job.Status == backgroundStatusFailed {
			fmt.Fprintf(&builder, "\n  error: %s", capRunes(strings.TrimSpace(job.Error), 400))
		} else if output := strings.TrimSpace(job.Output); output != "" {
			fmt.Fprintf(&builder, "\n  output: %s", capRunes(output, 600))
		}
	}
	return builder.String(), nil
}

func capRunes(value string, limit int) string {
	runes := []rune(strings.TrimSpace(value))
	if limit <= 0 || len(runes) <= limit {
		return string(runes)
	}
	return string(runes[:limit]) + "…"
}
