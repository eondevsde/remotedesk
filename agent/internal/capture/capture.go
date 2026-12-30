// Package capture ejecuta FFmpeg con el filtro ddagrab (DXGI Desktop Duplication)
// y entrega access units H.264 Annex-B listos para WebRTC. Prueba encoders de
// hardware (NVENC, QSV, AMF) en orden y cae a libx264 si ninguno funciona.
package capture

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Options configura la captura.
type Options struct {
	FFmpegPath     string        // ejecutable de FFmpeg (default "ffmpeg")
	FPS            int           // cuadros por segundo (default 30)
	Bitrate        string        // bitrate objetivo, ej. "4M" (default "4M")
	Monitor        int           // output_idx de ddagrab (default 0)
	Encoder        string        // auto | nvenc | qsv | amf | x264 (default "auto")
	StartupTimeout time.Duration // espera máxima del primer cuadro por encoder (default 8s)
	Log            *slog.Logger
}

// Info describe el encoder finalmente elegido.
type Info struct {
	Encoder string // nvenc | qsv | amf | x264
	Profile string // baseline | main
}

// Pipeline es una instancia de FFmpeg capturando y entregando access units.
type Pipeline struct {
	info   Info
	stderr *limitedBuffer

	ctx    context.Context
	cancel context.CancelFunc

	auCh    chan []byte
	done    chan struct{}
	waitErr error

	pending []byte
	samples chan []byte
}

type encoderCandidate struct {
	name    string
	profile string
	args    func(opts Options) []string
}

func candidates(opts Options) []encoderCandidate {
	all := []encoderCandidate{
		{
			name:    "nvenc",
			profile: "baseline",
			args: func(o Options) []string {
				return []string{
					"-c:v", "h264_nvenc", "-preset", "p1", "-tune", "ll",
					"-profile:v", "baseline", "-b:v", o.Bitrate, "-maxrate", o.Bitrate,
				}
			},
		},
		{
			name:    "qsv",
			profile: "baseline",
			args: func(o Options) []string {
				return []string{
					"-c:v", "h264_qsv", "-preset", "veryfast",
					"-profile:v", "baseline", "-b:v", o.Bitrate, "-maxrate", o.Bitrate,
				}
			},
		},
		{
			name:    "amf",
			profile: "baseline",
			args: func(o Options) []string {
				return []string{
					"-c:v", "h264_amf", "-quality", "speed", "-usage", "ultralowlatency",
					"-profile:v", "constrained_baseline", "-level", "4.2",
					"-b:v", o.Bitrate, "-maxrate", o.Bitrate,
				}
			},
		},
		{
			name:    "x264",
			profile: "baseline",
			args: func(o Options) []string {
				return []string{
					"-c:v", "libx264", "-preset", "ultrafast", "-tune", "zerolatency",
					"-profile:v", "baseline", "-b:v", o.Bitrate, "-maxrate", o.Bitrate,
					"-x264-params", "repeat-headers=1:aud=1:sliced-threads=0",
				}
			},
		},
	}

	want := strings.ToLower(strings.TrimSpace(opts.Encoder))
	if want == "" || want == "auto" {
		return all
	}
	for _, c := range all {
		if c.name == want {
			return []encoderCandidate{c}
		}
	}
	return nil
}

func normalize(opts *Options) {
	if opts.FPS <= 0 {
		opts.FPS = 30
	}
	if opts.Bitrate == "" {
		opts.Bitrate = "4M"
	}
	if opts.Encoder == "" {
		opts.Encoder = "auto"
	}
	if opts.FFmpegPath == "" {
		opts.FFmpegPath = "ffmpeg"
	}
	if opts.StartupTimeout <= 0 {
		opts.StartupTimeout = 8 * time.Second
	}
}

func buildArgs(opts Options, cand encoderCandidate) []string {
	filter := fmt.Sprintf(
		"ddagrab=output_idx=%d:framerate=%d:draw_mouse=1,hwdownload,format=bgra,format=yuv420p",
		opts.Monitor, opts.FPS,
	)
	gop := strconv.Itoa(opts.FPS) // keyframe cada ~1 segundo
	args := []string{
		"-hide_banner", "-loglevel", "error", "-nostdin",
		"-filter_complex", filter,
	}
	args = append(args, cand.args(opts)...)
	args = append(args,
		"-pix_fmt", "yuv420p",
		"-g", gop, "-bf", "0",
		"-an",
		"-f", "h264", "pipe:1",
	)
	return args
}

// Start inicia el pipeline probando los encoders disponibles en orden.
func Start(opts Options) (*Pipeline, Info, error) {
	normalize(&opts)

	if _, err := exec.LookPath(opts.FFmpegPath); err != nil {
		return nil, Info{}, fmt.Errorf("no se encontró FFmpeg (%q) en el PATH: %w", opts.FFmpegPath, err)
	}
	cands := candidates(opts)
	if len(cands) == 0 {
		return nil, Info{}, fmt.Errorf("encoder desconocido %q (usar auto | nvenc | qsv | amf | x264)", opts.Encoder)
	}

	var errs []string
	for _, cand := range cands {
		if opts.Log != nil {
			opts.Log.Info("probando captura con FFmpeg", "encoder", cand.name, "monitor", opts.Monitor, "fps", opts.FPS)
		}
		p, err := startCandidate(opts, cand)
		if err != nil {
			errs = append(errs, fmt.Sprintf("%s: %v", cand.name, err))
			continue
		}

		select {
		case first, ok := <-p.auCh:
			if !ok {
				p.cancel()
				<-p.done
				errs = append(errs, fmt.Sprintf("%s: %s", cand.name, p.describeFailure()))
				continue
			}
			p.pending = first
			if opts.Log != nil {
				opts.Log.Info("captura iniciada", "encoder", cand.name, "perfil", cand.profile)
			}
			return p, p.info, nil
		case <-time.After(opts.StartupTimeout):
			p.cancel()
			<-p.done
			errs = append(errs, fmt.Sprintf("%s: timeout esperando el primer cuadro (%s)", cand.name, p.stderrTail()))
		}
	}
	return nil, Info{}, fmt.Errorf("no se pudo iniciar la captura de pantalla: %s", strings.Join(errs, " | "))
}

func startCandidate(opts Options, cand encoderCandidate) (*Pipeline, error) {
	ctx, cancel := context.WithCancel(context.Background())

	cmd := exec.CommandContext(ctx, opts.FFmpegPath, buildArgs(opts, cand)...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		return nil, err
	}
	stderr := newLimitedBuffer(8 * 1024)
	cmd.Stderr = stderr
	if err := cmd.Start(); err != nil {
		cancel()
		return nil, err
	}

	p := &Pipeline{
		info:   Info{Encoder: cand.name, Profile: cand.profile},
		stderr: stderr,
		ctx:    ctx,
		cancel: cancel,
		auCh:   make(chan []byte, 8),
		done:   make(chan struct{}),
	}

	go func() {
		defer close(p.done)
		_ = ParseAnnexB(stdout, func(au []byte) bool {
			select {
			case p.auCh <- au:
				return true
			case <-ctx.Done():
				return false
			}
		})
		p.waitErr = cmd.Wait()
		close(p.auCh)
	}()

	return p, nil
}

// Info devuelve el encoder elegido.
func (p *Pipeline) Info() Info { return p.info }

// Samples devuelve el canal de access units H.264. Debe llamarse una sola vez.
func (p *Pipeline) Samples() <-chan []byte {
	if p.samples == nil {
		p.samples = make(chan []byte, 16)
		go func() {
			defer close(p.samples)
			if len(p.pending) > 0 {
				select {
				case p.samples <- p.pending:
				case <-p.ctx.Done():
					return
				}
				p.pending = nil
			}
			for {
				select {
				case au, ok := <-p.auCh:
					if !ok {
						return
					}
					select {
					case p.samples <- au:
					case <-p.ctx.Done():
						return
					}
				case <-p.ctx.Done():
					return
				}
			}
		}()
	}
	return p.samples
}

// Wait espera a que el proceso FFmpeg termine y devuelve su error (nil si
// terminó bien).
func (p *Pipeline) Wait() error {
	<-p.done
	return p.waitErr
}

// Stop mata FFmpeg (si sigue vivo) y espera a que termine. Es idempotente.
func (p *Pipeline) Stop() {
	p.cancel()
	<-p.done
}

func (p *Pipeline) describeFailure() string {
	detail := p.stderrTail()
	if p.waitErr != nil {
		if detail != "" {
			return p.waitErr.Error() + ": " + detail
		}
		return p.waitErr.Error()
	}
	if detail != "" {
		return "el proceso terminó sin salida: " + detail
	}
	return "el proceso terminó sin producir video"
}

func (p *Pipeline) stderrTail() string {
	s := strings.TrimSpace(p.stderr.String())
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > 300 {
		s = s[len(s)-300:]
	}
	return s
}

// limitedBuffer guarda los últimos max bytes escritos (para diagnósticos).
type limitedBuffer struct {
	mu  sync.Mutex
	max int
	buf []byte
}

func newLimitedBuffer(max int) *limitedBuffer {
	return &limitedBuffer{max: max}
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.buf = append(b.buf, p...)
	if len(b.buf) > b.max {
		b.buf = append([]byte(nil), b.buf[len(b.buf)-b.max:]...)
	}
	return len(p), nil
}

func (b *limitedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return string(b.buf)
}

// ErrNoFrames se devuelve cuando el pipeline no produjo ningún cuadro.
var ErrNoFrames = errors.New("sin cuadros de video")
