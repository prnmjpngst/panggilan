package main

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type PlaybackState struct {
	Active      bool   `json:"active"`
	Kind        string `json:"kind,omitempty"`
	Single      bool   `json:"single,omitempty"`
	Plate       string `json:"plate,omitempty"`
	Destination string `json:"destination,omitempty"`
	Kicker      string `json:"kicker,omitempty"`
	Title       string `json:"title,omitempty"`
	StartedAt   string `json:"startedAt,omitempty"`
	UpdatedAt   string `json:"updatedAt,omitempty"`
}

type PlaybackManager struct {
	mu    sync.RWMutex
	state PlaybackState
}

func NewPlaybackManager() *PlaybackManager {
	return &PlaybackManager{}
}

func (p *PlaybackManager) Set(state PlaybackState) {
	p.mu.Lock()
	p.state = state
	p.mu.Unlock()
}

func (p *PlaybackManager) Clear() {
	p.mu.Lock()
	p.state = PlaybackState{Active: false, UpdatedAt: formatISO(time.Now())}
	p.mu.Unlock()
}

func (p *PlaybackManager) Get() PlaybackState {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.state
}

type audioStep struct {
	clip    string
	delayMs int
}

type audioTask struct {
	kind        string
	vehicle     *Vehicle
	command     *Command
	playID      string
	single      bool
	singleClip  string
	kicker      string
	title       string
	plate       string
	destination string
	clips       []audioStep
	repeats     int
}

func audioDestinationForResult(result string) string {
	if strings.EqualFold(strings.TrimSpace(result), "LULUS") {
		return "LOKET PENGAMBILAN"
	}
	return "RUANG PENGUJI"
}

func buildAudioClips(plate string, gagal bool) []audioStep {
	upper := strings.ToUpper(plate)
	chars := make([]rune, 0, len(upper))
	plateClips := make([]string, 0, len(upper))
	for _, ch := range upper {
		if (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') {
			chars = append(chars, ch)
			if ch >= '0' && ch <= '9' {
				plateClips = append(plateClips, string(ch)+".mp3")
			} else {
				plateClips = append(plateClips, strings.ToLower(string(ch))+".mp3")
			}
		}
	}
	tujuan := "loket-pengambilan.mp3"
	if gagal {
		tujuan = "ruang-penguji.mp3"
	}
	steps := []audioStep{{clip: "panggilan.mp3"}}
	steps = append(steps, buildPlateSteps(plateClips, chars)...)
	steps = append(steps, audioStep{clip: tujuan}, audioStep{clip: "saya-ulangi.mp3"})
	steps = append(steps, buildPlateSteps(plateClips, chars)...)
	steps = append(steps, audioStep{clip: tujuan})
	return steps
}

func buildPlateSteps(plateClips []string, chars []rune) []audioStep {
	steps := make([]audioStep, 0, len(plateClips)*2)
	for idx, clip := range plateClips {
		steps = append(steps, audioStep{clip: clip})
		if idx >= len(plateClips)-1 {
			continue
		}
		current, next := chars[idx], chars[idx+1]
		currentLetter := current >= 'A' && current <= 'Z'
		nextLetter := next >= 'A' && next <= 'Z'
		currentDigit := current >= '0' && current <= '9'
		nextDigit := next >= '0' && next <= '9'
		delay := 80
		switch {
		case currentLetter && nextDigit:
			delay = 160
		case currentDigit && nextDigit:
			delay = 80
		case currentDigit && nextLetter:
			delay = 160
		case currentLetter && nextLetter:
			delay = 40
		}
		steps = append(steps, audioStep{delayMs: delay})
	}
	return steps
}

func prepareAudioCache(cfg *Config) (string, error) {
	baseDir := filepath.Dir(cfg.DBFile)
	if baseDir == "" || baseDir == "." {
		baseDir = "data"
	}
	cacheDir := filepath.Join(baseDir, "audio-cache")
	if err := os.MkdirAll(cacheDir, 0755); err != nil {
		return "", err
	}
	sub, err := fs.Sub(webFiles, "web/audio")
	if err != nil {
		return "", err
	}
	entries, err := fs.ReadDir(sub, ".")
	if err != nil {
		return "", err
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(strings.ToLower(entry.Name()), ".mp3") {
			continue
		}
		dest := filepath.Join(cacheDir, entry.Name())
		if info, err := os.Stat(dest); err == nil && info.Size() > 0 {
			continue
		}
		data, err := fs.ReadFile(sub, entry.Name())
		if err != nil {
			return "", err
		}
		if err := os.WriteFile(dest, data, 0644); err != nil {
			return "", err
		}
	}
	return cacheDir, nil
}

func playMpvClip(ctx context.Context, mpvPath, audioDevice, audioDir, clipName string) (bool, string) {
	filePath := filepath.Join(audioDir, clipName)
	if _, err := os.Stat(filePath); err != nil {
		return false, "clip tidak ditemukan: " + clipName
	}
	args := []string{"--no-config", "--no-video", "--no-terminal", "--msg-level=all=error"}
	if strings.TrimSpace(audioDevice) != "" {
		args = append(args, "--audio-device="+strings.TrimSpace(audioDevice))
	}
	args = append(args, filePath)
	clipCtx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(clipCtx, mpvPath, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return false, msg
	}
	return true, ""
}

func targetServerAudio(target *string) bool {
	if target == nil {
		return true
	}
	trimmed := strings.TrimSpace(*target)
	return trimmed == "" || strings.EqualFold(trimmed, "server-audio")
}

func StartAudioWorker(cfg *Config, store *Store, playback *PlaybackManager) error {
	mpvPath := strings.TrimSpace(cfg.MpvPath)
	if mpvPath == "" {
		mpvPath = "mpv"
	}
	resolved, err := exec.LookPath(mpvPath)
	if err != nil {
		return errors.New("mpv tidak ditemukan; install mpv terlebih dahulu (sudo apt install -y mpv)")
	}
	audioDir, err := prepareAudioCache(cfg)
	if err != nil {
		return errors.New("gagal menyiapkan audio cache: " + err.Error())
	}
	log.Printf("[audio] server audio worker aktif (mpv=%s, cache=%s)", resolved, audioDir)
	go audioWorkerLoop(cfg, store, playback, resolved, audioDir)
	return nil
}

func audioWorkerLoop(cfg *Config, store *Store, playback *PlaybackManager, mpvPath, audioDir string) {
	processedPlays := map[string]bool{}
	processedCommands := map[string]bool{}
	lastRegister := time.Time{}

	for {
		now := time.Now()
		if now.Sub(lastRegister) >= 10*time.Second {
			lastRegister = now
			_, _ = store.RegisterDevice("server-audio", cfg.ServerAudioDeviceName, formatISO(now))
		}
		paused, _ := store.GetPaused()
		if paused {
			time.Sleep(300 * time.Millisecond)
			continue
		}

		_ = store.ExpireStalePlayRequests(now, time.Duration(cfg.PlayRequestTTLMs)*time.Millisecond)
		vehicles, _ := store.ListVisibleVehicles(formatISO(now))
		task := findServerVehicleTask(cfg, vehicles, processedPlays)
		if task == nil {
			commands, _ := store.ListCommands(true)
			task = findServerCommandTask(cfg, commands, processedCommands)
		}
		if task == nil {
			time.Sleep(300 * time.Millisecond)
			continue
		}

		// Mark processed before playing so the same request cannot be picked twice.
		if task.command != nil {
			processedCommands[task.command.ID] = true
		} else if task.vehicle != nil {
			processedPlays[task.playID] = true
		}

		runAudioTask(cfg, store, playback, mpvPath, audioDir, task)
	}
}

func findServerVehicleTask(cfg *Config, items []Vehicle, processed map[string]bool) *audioTask {
	for i := range items {
		v := &items[i]
		if v.PlayRequestedAt == nil || strings.TrimSpace(*v.PlayRequestedAt) == "" {
			continue
		}
		if !targetServerAudio(v.PlayTargetDevice) {
			continue
		}
		if v.PlayedAt != nil && strings.TrimSpace(*v.PlayedAt) != "" &&
			strings.Compare(*v.PlayRequestedAt, *v.PlayedAt) <= 0 {
			continue
		}
		playID := ""
		if v.PlayRequestID != nil && strings.TrimSpace(*v.PlayRequestID) != "" {
			playID = strings.TrimSpace(*v.PlayRequestID)
		} else {
			playID = v.ID + ":" + *v.PlayRequestedAt
		}
		if processed[playID] {
			continue
		}
		result := strings.TrimSpace(v.Result())
		gagal := !strings.EqualFold(result, "LULUS")
		repeats := cfg.AudioRepeatCount
		if repeats < 1 {
			repeats = 1
		}
		return &audioTask{
			kind:        "vehicle",
			vehicle:     v,
			playID:      playID,
			kicker:      "PANGGILAN",
			plate:       v.Plate(),
			destination: audioDestinationForResult(result),
			clips:       buildAudioClips(v.Plate(), gagal),
			repeats:     repeats,
		}
	}
	return nil
}

func findServerCommandTask(cfg *Config, commands []Command, processed map[string]bool) *audioTask {
	for i := range commands {
		c := &commands[i]
		if c.DoneAt != nil && strings.TrimSpace(*c.DoneAt) != "" {
			continue
		}
		if !targetServerAudio(c.TargetDevice) {
			continue
		}
		if processed[c.ID] {
			continue
		}
		typ := strings.ToLower(strings.TrimSpace(c.Type))
		if typ == "mulai-uji" {
			return &audioTask{
				kind:       "command",
				command:    c,
				single:     true,
				singleClip: "mulai-uji.mp3",
				kicker:     "INFORMASI",
				title:      "MULAI UJI",
			}
		}
		if typ == "indonesia-raya" {
			return &audioTask{
				kind:       "command",
				command:    c,
				single:     true,
				singleClip: "indonesia-raya.mp3",
				kicker:     "LAGU KEBANGSAAN",
				title:      "INDONESIA RAYA",
			}
		}
		plate := c.Plate
		gagal := c.Gagal
		dest := "LOKET PENGAMBILAN"
		if gagal {
			dest = "RUANG PENGUJI"
		}
		return &audioTask{
			kind:        "command",
			command:     c,
			kicker:      "PANGGILAN",
			plate:       plate,
			destination: dest,
			clips:       buildAudioClips(plate, gagal),
			repeats:     1,
		}
	}
	return nil
}

func runAudioTask(cfg *Config, store *Store, playback *PlaybackManager, mpvPath, audioDir string, task *audioTask) {
	started := formatISO(time.Now())
	state := PlaybackState{
		Active:      true,
		Kind:        task.kind,
		Single:      task.single,
		Plate:       task.plate,
		Destination: task.destination,
		Kicker:      task.kicker,
		Title:       task.title,
		StartedAt:   started,
		UpdatedAt:   started,
	}
	playback.Set(state)

	success := true
	errMsg := ""
	playOne := func(clip string) {
		if !success {
			return
		}
		ok, errText := playMpvClip(context.Background(), mpvPath, cfg.MpvAudioDevice, audioDir, clip)
		if !ok {
			success = false
			errMsg = errText
			log.Printf("[audio] gagal memutar %s: %s", clip, errText)
		}
	}

	if task.single {
		playOne(task.singleClip)
	} else {
		repeats := task.repeats
		if repeats < 1 {
			repeats = 1
		}
		for r := 0; r < repeats && success; r++ {
			for _, step := range task.clips {
				if !success {
					break
				}
				if step.delayMs > 0 {
					time.Sleep(time.Duration(step.delayMs) * time.Millisecond)
				}
				if step.clip != "" {
					playOne(step.clip)
				}
			}
			if r < repeats-1 && cfg.AudioRepeatDelayMs > 0 && success {
				time.Sleep(time.Duration(cfg.AudioRepeatDelayMs) * time.Millisecond)
			}
		}
	}

	playback.Clear()
	now := formatISO(time.Now())
	if task.command != nil {
		if _, err := store.MarkCommandDone(task.command.ID, success, errMsg, now); err != nil {
			log.Printf("[audio] gagal konfirmasi command %s: %v", task.command.ID, err)
		}
	} else if task.vehicle != nil {
		if _, err := store.PlayedVehicle(task.vehicle.ID, success, errMsg, now); err != nil {
			log.Printf("[audio] gagal konfirmasi played %s: %v", task.vehicle.ID, err)
		}
	}
}
