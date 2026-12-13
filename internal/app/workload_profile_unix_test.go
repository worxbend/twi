//go:build unix

package app

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"runtime/pprof"
	"slices"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"
)

type profileStats struct {
	mu              sync.Mutex
	views, received int
	renderTimes     []time.Duration
	arrivalTimes    []time.Duration
	first           chan struct{}
	once            sync.Once
}
type profiledShell struct {
	shellModel
	stats *profileStats
}

func (m profiledShell) Init() tea.Cmd { return scheduleFrameTick(&m.shellModel) }
func (m profiledShell) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	updated, cmd := m.shellModel.Update(msg)
	if event, ok := msg.(chatClientMessageMsg); ok && event.ok {
		m.stats.mu.Lock()
		m.stats.received++
		m.stats.arrivalTimes = append(m.stats.arrivalTimes, time.Since(event.message.Timestamp))
		m.stats.mu.Unlock()
	}
	return profiledShell{updated.(shellModel), m.stats}, cmd
}
func (m profiledShell) View() tea.View {
	start := time.Now()
	view := m.shellModel.View()
	elapsed := time.Since(start)
	m.stats.mu.Lock()
	m.stats.views++
	m.stats.renderTimes = append(m.stats.renderTimes, elapsed)
	m.stats.mu.Unlock()
	m.stats.once.Do(func() { close(m.stats.first) })
	return view
}

type profileWriter struct {
	delay         time.Duration
	writes, bytes atomic.Uint64
}

func (w *profileWriter) Write(data []byte) (int, error) {
	if w.delay > 0 {
		time.Sleep(w.delay)
	}
	w.writes.Add(1)
	w.bytes.Add(uint64(len(data)))
	return len(data), nil
}

var _ io.Writer = (*profileWriter)(nil)

type tuiRuntimeMessageStats struct {
	OfferedMessages               int     `json:"offered_messages"`
	ProcessedMessages             int     `json:"processed_messages"`
	DroppedMessages               int     `json:"dropped_messages"`
	QueuedAtShutdown              int     `json:"queued_at_shutdown"`
	ArrivalLatencyP95Milliseconds float64 `json:"arrival_latency_p95_ms"`
	ArrivalLatencyMaxMilliseconds float64 `json:"arrival_latency_max_ms"`
	InputQueueCapacity            int     `json:"input_queue_capacity"`
	InputQueuePeak                int     `json:"input_queue_peak"`
}

type tuiRuntimeRenderStats struct {
	Views                   int     `json:"views"`
	ViewsPerSecond          float64 `json:"views_per_second"`
	TerminalWritesPerSecond float64 `json:"terminal_writes_per_second"`
	TerminalBytesPerSecond  float64 `json:"terminal_bytes_per_second"`
	ViewP95Milliseconds     float64 `json:"view_p95_ms"`
}

type tuiRuntimeMemoryStats struct {
	AllocatedBytesPerSecond float64 `json:"allocated_bytes_per_second"`
	AllocationsPerSecond    float64 `json:"allocations_per_second"`
	LiveHeapBytes           int64   `json:"post_run_live_heap_delta_bytes"`
}

type tuiRuntimeResult struct {
	Workload               string  `json:"workload"`
	Channels               int     `json:"channels"`
	DurationSeconds        float64 `json:"duration_seconds"`
	ProcessCPUSeconds      float64 `json:"process_cpu_seconds"`
	CoreUtilizationPercent float64 `json:"core_utilization_percent"`
	tuiRuntimeMessageStats
	tuiRuntimeRenderStats
	tuiRuntimeMemoryStats
}

func processCPU(t *testing.T) float64 {
	t.Helper()
	var usage syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_SELF, &usage); err != nil {
		t.Fatal(err)
	}
	return float64(usage.Utime.Sec+usage.Stime.Sec) + float64(usage.Utime.Usec+usage.Stime.Usec)/1e6
}

// TestTUIRuntimeProfile runs the real Bubble Tea event loop and renderer. The
// writer discards screen bytes, or deliberately delays them. A bounded 128-event
// producer offers 100 messages/s independently of UI processing, making pressure
// visible rather than silently lowering the offered rate to match the renderer.
// This opt-in workload writes only to the requested artifact directory.
func TestTUIRuntimeProfile(t *testing.T) {
	directory := os.Getenv("TWI_TUI_PROFILE_DIR")
	if directory == "" {
		t.Skip("set TWI_TUI_PROFILE_DIR to collect a real TUI workload profile")
	}
	if err := os.MkdirAll(directory, 0700); err != nil {
		t.Fatal(err)
	}
	duration := 3 * time.Second
	if value := os.Getenv("TWI_TUI_PROFILE_DURATION"); value != "" {
		parsed, err := time.ParseDuration(value)
		if err != nil || parsed < time.Second || parsed > time.Minute {
			t.Fatal("profile duration must be 1s to 1m")
		}
		duration = parsed
	}
	type scenario struct {
		workload tuiWorkload
		delay    time.Duration
	}
	scenarios := []scenario{{tuiWorkloads[0], 0}, {tuiWorkloads[1], 0}, {tuiWorkloads[3], 0}, {tuiWorkloads[4], 0}, {tuiWorkloads[3], 25 * time.Millisecond}}
	results := make([]tuiRuntimeResult, 0, len(scenarios))
	for _, scenario := range scenarios {
		name := scenario.workload.name
		if scenario.delay > 0 {
			name += "-slow-terminal"
		}
		t.Run(name, func(t *testing.T) {
			var result tuiRuntimeResult
			pprof.Do(context.Background(), pprof.Labels("workload", name), func(context.Context) {
				result = profileRuntimeWorkload(t, name, scenario.workload, scenario.delay, duration)
			})
			results = append(results, result)
			t.Logf("views %.1f/s writes %.1f/s CPU %.1f%% p95 %.2fms queue %d/128 drops %d", result.ViewsPerSecond, result.TerminalWritesPerSecond, result.CoreUtilizationPercent, result.ViewP95Milliseconds, result.InputQueuePeak, result.DroppedMessages)
		})
	}
	data, err := json.MarshalIndent(results, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(directory, "runtime.json"), append(data, '\n'), 0600); err != nil {
		t.Fatal(err)
	}
}

type profiledRuntime struct {
	model    shellModel
	stats    *profileStats
	writer   *profileWriter
	program  *tea.Program
	finished chan error
}

type workloadCounters struct {
	offered, dropped, peak atomic.Int64
}

type workloadLoadResult struct {
	before, after          runtime.MemStats
	elapsed, cpu           float64
	offered, dropped, peak int
	queueCap               int
}

func profileRuntimeWorkload(t *testing.T, name string, workload tuiWorkload, delay, duration time.Duration) tuiRuntimeResult {
	t.Helper()
	rt := startProfiledProgram(t, workload, delay)
	defer rt.program.Kill()
	load := runWorkloadLoad(t, rt, workload, duration)
	return summarizeRuntimeResult(name, workload, rt, load)
}

func startProfiledProgram(t *testing.T, workload tuiWorkload, delay time.Duration) *profiledRuntime {
	t.Helper()
	model := buildWorkloadModel(workload, nil, time.Now().UTC())
	stats := &profileStats{first: make(chan struct{})}
	writer := &profileWriter{delay: delay}
	program := tea.NewProgram(
		profiledShell{model, stats},
		tea.WithInput(nil),
		tea.WithOutput(writer),
		tea.WithWindowSize(120, 40),
		tea.WithColorProfile(colorprofile.TrueColor),
		tea.WithEnvironment([]string{"TERM=xterm-256color", "COLORTERM=truecolor"}),
		tea.WithoutSignalHandler(),
	)
	finished := make(chan error, 1)
	go func() { _, err := program.Run(); finished <- err }()
	select {
	case <-stats.first:
	case err := <-finished:
		t.Fatalf("program startup failed: %v", err)
	case <-time.After(5 * time.Second):
		program.Kill()
		t.Fatal("program startup timed out")
	}
	// Let the startup render flush before measuring terminal writes and CPU.
	time.Sleep(75 * time.Millisecond)
	stats.mu.Lock()
	stats.views, stats.received = 0, 0
	stats.renderTimes, stats.arrivalTimes = nil, nil
	stats.mu.Unlock()
	writer.writes.Store(0)
	writer.bytes.Store(0)
	return &profiledRuntime{model: model, stats: stats, writer: writer, program: program, finished: finished}
}

func runWorkloadLoad(t *testing.T, rt *profiledRuntime, workload tuiWorkload, duration time.Duration) workloadLoadResult {
	t.Helper()
	runtime.GC()
	var before runtime.MemStats
	runtime.ReadMemStats(&before)
	cpuStart := processCPU(t)
	start := time.Now()

	ctx, cancel := context.WithCancel(context.Background())
	input := make(chan chatClientMessageMsg, 128)
	var counts workloadCounters
	stopped, generated := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stopped)
		for {
			select {
			case <-ctx.Done():
				return
			case message := <-input:
				rt.program.Send(message)
			}
		}
	}()
	go func() {
		defer close(generated)
		feedWorkloadMessages(ctx, rt.model.channels.channelNames(), workload, input, &counts)
	}()

	timer := time.NewTimer(duration)
	select {
	case <-timer.C:
	case err := <-rt.finished:
		cancel()
		t.Fatalf("program stopped early: %v", err)
	}
	cancel()
	<-generated
	rt.program.Quit()
	select {
	case err := <-rt.finished:
		if err != nil && !errors.Is(err, tea.ErrProgramKilled) {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("program failed to stop")
	}
	<-stopped

	var after runtime.MemStats
	runtime.ReadMemStats(&after)
	return workloadLoadResult{
		before:   before,
		after:    after,
		elapsed:  time.Since(start).Seconds(),
		cpu:      processCPU(t) - cpuStart,
		offered:  int(counts.offered.Load()),
		dropped:  int(counts.dropped.Load()),
		peak:     int(counts.peak.Load()),
		queueCap: cap(input),
	}
}

func feedWorkloadMessages(ctx context.Context, channels []string, workload tuiWorkload, input chan<- chatClientMessageMsg, counts *workloadCounters) {
	if workload.arrivals == 0 {
		<-ctx.Done()
		return
	}
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	next := workload.backlog
	for {
		select {
		case <-ctx.Done():
			return
		case at := <-ticker.C:
			index := int(counts.offered.Add(1)) - 1
			message := chatClientMessageMsg{message: workloadMessage(channels[index%len(channels)], next, at), ok: true}
			next++
			select {
			case input <- message:
			default:
				counts.dropped.Add(1)
			}
			depth := int64(len(input))
			for old := counts.peak.Load(); depth > old; old = counts.peak.Load() {
				if counts.peak.CompareAndSwap(old, depth) {
					break
				}
			}
		}
	}
}

func summarizeRuntimeResult(name string, workload tuiWorkload, rt *profiledRuntime, load workloadLoadResult) tuiRuntimeResult {
	rt.stats.mu.Lock()
	views, received := rt.stats.views, rt.stats.received
	times := append([]time.Duration(nil), rt.stats.renderTimes...)
	arrivals := append([]time.Duration(nil), rt.stats.arrivalTimes...)
	rt.stats.mu.Unlock()

	slices.Sort(times)
	slices.Sort(arrivals)
	var arrivalP95, arrivalMax time.Duration
	if len(arrivals) > 0 {
		arrivalP95 = arrivals[(len(arrivals)-1)*95/100]
		arrivalMax = arrivals[len(arrivals)-1]
	}
	var p95 time.Duration
	if len(times) > 0 {
		p95 = times[(len(times)-1)*95/100]
	}
	runtime.GC()
	var retained runtime.MemStats
	runtime.ReadMemStats(&retained)
	live := int64(retained.HeapAlloc) - int64(load.before.HeapAlloc)
	result := tuiRuntimeResult{
		Workload:               name,
		Channels:               workload.channels,
		DurationSeconds:        load.elapsed,
		ProcessCPUSeconds:      load.cpu,
		CoreUtilizationPercent: load.cpu / load.elapsed * 100,
		tuiRuntimeMessageStats: tuiRuntimeMessageStats{
			OfferedMessages:               load.offered,
			ProcessedMessages:             received,
			DroppedMessages:               load.dropped,
			QueuedAtShutdown:              max(0, load.offered-received-load.dropped),
			ArrivalLatencyP95Milliseconds: float64(arrivalP95) / float64(time.Millisecond),
			ArrivalLatencyMaxMilliseconds: float64(arrivalMax) / float64(time.Millisecond),
			InputQueueCapacity:            load.queueCap,
			InputQueuePeak:                load.peak,
		},
		tuiRuntimeRenderStats: tuiRuntimeRenderStats{
			Views:                   views,
			ViewsPerSecond:          float64(views) / load.elapsed,
			TerminalWritesPerSecond: float64(rt.writer.writes.Load()) / load.elapsed,
			TerminalBytesPerSecond:  float64(rt.writer.bytes.Load()) / load.elapsed,
			ViewP95Milliseconds:     float64(p95) / float64(time.Millisecond),
		},
		tuiRuntimeMemoryStats: tuiRuntimeMemoryStats{
			AllocatedBytesPerSecond: float64(load.after.TotalAlloc-load.before.TotalAlloc) / load.elapsed,
			AllocationsPerSecond:    float64(load.after.Mallocs-load.before.Mallocs) / load.elapsed,
			LiveHeapBytes:           live,
		},
	}
	runtime.KeepAlive(&rt.model)
	return result
}

func TestTUIRuntimeResultMarshalsFlatJSON(t *testing.T) {
	data, err := json.Marshal(tuiRuntimeResult{Workload: "demo"})
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	wantKeys := []string{
		"workload", "channels", "duration_seconds", "process_cpu_seconds", "core_utilization_percent",
		"offered_messages", "processed_messages", "dropped_messages", "queued_at_shutdown",
		"arrival_latency_p95_ms", "arrival_latency_max_ms", "input_queue_capacity", "input_queue_peak",
		"views", "views_per_second", "terminal_writes_per_second", "terminal_bytes_per_second", "view_p95_ms",
		"allocated_bytes_per_second", "allocations_per_second", "post_run_live_heap_delta_bytes",
	}
	if len(got) != len(wantKeys) {
		t.Fatalf("marshaled %d keys, want %d: %v", len(got), len(wantKeys), got)
	}
	for _, key := range wantKeys {
		if _, ok := got[key]; !ok {
			t.Errorf("missing flat JSON key %q", key)
		}
	}
}
