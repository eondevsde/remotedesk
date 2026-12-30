package agent

import (
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/pion/webrtc/v4"
	"github.com/pion/webrtc/v4/pkg/media"

	"remotedesk/agent/internal/capture"
)

// streamer comparte una única captura FFmpeg + track H.264 entre todas las
// sesiones de visores conectados. La captura arranca con el primer visor y se
// detiene cuando se va el último.
type streamer struct {
	opts    capture.Options
	fps     int
	log     *slog.Logger
	onError func(err error)

	mu     sync.Mutex
	active *streamSession
}

type streamSession struct {
	track    *webrtc.TrackLocalStaticSample
	pipeline *capture.Pipeline
	info     capture.Info
	refs     int
	closing  bool
}

// Lease representa el uso de la captura por parte de una sesión.
type Lease struct {
	stream   *streamer
	ss       *streamSession
	released bool
}

func newStreamer(opts capture.Options, log *slog.Logger, onError func(error)) *streamer {
	fps := opts.FPS
	if fps <= 0 {
		fps = 30
	}
	return &streamer{opts: opts, fps: fps, log: log, onError: onError}
}

// Acquire obtiene el track H.264 compartido, arrancando la captura si hace falta.
func (s *streamer) Acquire() (*Lease, error) {
	s.mu.Lock()
	if s.active != nil {
		s.active.refs++
		ss := s.active
		s.mu.Unlock()
		return &Lease{stream: s, ss: ss}, nil
	}
	s.mu.Unlock()

	pipeline, info, err := capture.Start(s.opts)
	if err != nil {
		return nil, err
	}

	fmtp := "level-asymmetry-allowed=1;packetization-mode=1;profile-level-id=" + profileLevelID(info.Profile)
	track, err := webrtc.NewTrackLocalStaticSample(webrtc.RTPCodecCapability{
		MimeType:    webrtc.MimeTypeH264,
		ClockRate:   90000,
		SDPFmtpLine: fmtp,
	}, "video", "remotedesk")
	if err != nil {
		pipeline.Stop()
		return nil, fmt.Errorf("crear track de video: %w", err)
	}

	s.mu.Lock()
	if s.active != nil {
		// Otra sesión ganó la carrera y ya arrancó una captura.
		s.active.refs++
		ss := s.active
		s.mu.Unlock()
		pipeline.Stop()
		return &Lease{stream: s, ss: ss}, nil
	}
	ss := &streamSession{track: track, pipeline: pipeline, info: info, refs: 1}
	s.active = ss
	s.mu.Unlock()

	go s.pump(ss)
	return &Lease{stream: s, ss: ss}, nil
}

func (s *streamer) pump(ss *streamSession) {
	duration := time.Second / time.Duration(s.fps)
	var headers h264Headers
	for au := range ss.pipeline.Samples() {
		au = headers.process(au)
		if err := ss.track.WriteSample(media.Sample{Data: au, Duration: duration}); err != nil {
			s.log.Debug("WriteSample", "err", err)
		}
	}
	waitErr := ss.pipeline.Wait()
	ss.pipeline.Stop()

	s.mu.Lock()
	closing := ss.closing
	if s.active == ss {
		s.active = nil
	}
	s.mu.Unlock()

	if closing {
		return
	}
	err := waitErr
	if err == nil {
		err = errors.New("la captura se detuvo inesperadamente")
	} else {
		err = fmt.Errorf("la captura de pantalla falló: %w", err)
	}
	s.log.Error("pipeline de captura terminado", "err", err)
	if s.onError != nil {
		s.onError(err)
	}
}

// Track devuelve el track de video para agregar a la PeerConnection.
func (l *Lease) Track() *webrtc.TrackLocalStaticSample { return l.ss.track }

// Encoder devuelve el nombre del encoder en uso (nvenc/qsv/amf/x264).
func (l *Lease) Encoder() string { return l.ss.info.Encoder }

// Release libera la sesión; si era la última, detiene la captura.
func (l *Lease) Release() {
	if l == nil || l.stream == nil {
		return
	}
	s := l.stream
	s.mu.Lock()
	if l.released {
		s.mu.Unlock()
		return
	}
	l.released = true
	var toStop *streamSession
	l.ss.refs--
	if l.ss.refs <= 0 && s.active == l.ss {
		l.ss.closing = true
		s.active = nil
		toStop = l.ss
	}
	s.mu.Unlock()

	if toStop != nil {
		toStop.pipeline.Stop()
	}
}

func profileLevelID(profile string) string {
	switch profile {
	case "main":
		return "4d001f"
	case "high":
		return "64001f"
	default:
		return "42e01f"
	}
}
