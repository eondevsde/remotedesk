package capture

import (
	"bufio"
	"io"
)

// NAL unit types de H.264 (ISO/IEC 14496-10).
const (
	nalTypeIDR    = 5
	nalTypeSEI    = 6
	nalTypeSPS    = 7
	nalTypePPS    = 8
	nalTypeAUD    = 9
	nalTypeVCLMin = 1
	nalTypeVCLMax = 5
)

// ParseAnnexB lee un bytestream H.264 Annex-B (como el que escribe FFmpeg con
// -f h264) y entrega access units completos (una imagen por access unit),
// listos para pasarle a Pion como media.Sample. Si emit devuelve false, se
// detiene.
//
// Se soportan imágenes con múltiples slices (p. ej. libx264 con
// sliced-threads): una nueva imagen empieza cuando aparece un slice con
// first_mb_in_slice == 0, cuando llega un AUD o cuando llegan SPS/PPS/SEI
// después de un slice. Los slices siguientes de la misma imagen se agregan al
// access unit en curso.
func ParseAnnexB(r io.Reader, emit func(au []byte) bool) error {
	nr := &naluReader{r: bufio.NewReaderSize(r, 128*1024)}

	var au []byte
	hasVCL := false
	curFirstMBZero := false
	hasAUD := false

	flush := func() bool {
		if len(au) == 0 {
			return true
		}
		ok := emit(au)
		au = au[:0]
		hasVCL = false
		curFirstMBZero = false
		return ok
	}

	for {
		nal, err := nr.next()
		if err == io.EOF {
			flush()
			return nil
		}
		if err != nil {
			return err
		}
		if len(nal) == 0 {
			continue
		}

		nalType := nal[0] & 0x1F
		switch {
		case nalType == nalTypeAUD:
			// Delimitador de access unit: cierra el anterior y no se envía.
			if !flush() {
				return nil
			}
			hasAUD = true
			continue
		case nalType == nalTypeSPS || nalType == nalTypePPS || nalType == nalTypeSEI:
			// Cabeceras/SEI pertenecen a la imagen que sigue.
			if hasVCL {
				if !flush() {
					return nil
				}
			}
		case nalType >= nalTypeVCLMin && nalType <= nalTypeVCLMax:
			firstMBZero := sliceFirstMBZero(nal)
			if hasVCL {
				// Si el slice en curso ya empezó una imagen y este también
				// arranca en el macrobloque 0, es una imagen nueva.
				if !hasAUD && curFirstMBZero && firstMBZero {
					if !flush() {
						return nil
					}
				}
			}
			hasVCL = true
			if firstMBZero {
				curFirstMBZero = true
			}
		}

		// Prefijo Annex-B de 4 bytes para cada NAL del access unit.
		au = append(au, 0x00, 0x00, 0x00, 0x01)
		au = append(au, nal...)
	}
}

// sliceFirstMBZero indica si el slice header arranca con
// first_mb_in_slice == 0 (primer slice de una imagen).
func sliceFirstMBZero(nal []byte) bool {
	if len(nal) < 2 {
		return true
	}
	// Se necesita el primer bit del RBSP (ue(v) = 0 se codifica como "1").
	// Se quita el byte de cabecera NAL y se deshacen los bytes de emulación
	// preventiva (00 00 03 -> 00 00) en los primeros bytes.
	head := make([]byte, 0, 8)
	for i := 1; i < len(nal) && len(head) < 8; i++ {
		if i >= 3 && nal[i] == 0x03 && nal[i-1] == 0x00 && nal[i-2] == 0x00 {
			continue
		}
		head = append(head, nal[i])
	}
	if len(head) == 0 {
		return true
	}
	// first_mb_in_slice == 0  <=>  primer bit == 1.
	return head[0]&0x80 != 0
}

// naluReader extrae NAL units (sin start code) de un bytestream Annex-B.
type naluReader struct {
	r   *bufio.Reader
	buf []byte
	eof bool
}

func (nr *naluReader) next() ([]byte, error) {
	tmp := make([]byte, 64*1024)
	for {
		idx := findStartCode(nr.buf)
		if idx >= 0 {
			naluStart := idx + 3
			if next := findStartCode(nr.buf[naluStart:]); next >= 0 {
				nal := trimTrailingZeros(nr.buf[naluStart : naluStart+next])
				rest := nr.buf[naluStart+next:]
				restCopy := make([]byte, len(rest))
				copy(restCopy, rest)
				nr.buf = restCopy
				return nal, nil
			}
			if nr.eof {
				nal := trimTrailingZeros(nr.buf[naluStart:])
				nr.buf = nr.buf[:0]
				if len(nal) == 0 {
					return nil, io.EOF
				}
				return nal, nil
			}
		} else if nr.eof {
			return nil, io.EOF
		}

		n, err := nr.r.Read(tmp)
		if n > 0 {
			nr.buf = append(nr.buf, tmp[:n]...)
		}
		if err != nil {
			if err == io.EOF {
				nr.eof = true
				continue
			}
			return nil, err
		}
	}
}

// findStartCode devuelve el índice del primer prefijo 00 00 01, o -1.
func findStartCode(b []byte) int {
	for i := 0; i+2 < len(b); i++ {
		if b[i] == 0 && b[i+1] == 0 && b[i+2] == 1 {
			return i
		}
	}
	return -1
}

func trimTrailingZeros(b []byte) []byte {
	for len(b) > 0 && b[len(b)-1] == 0 {
		b = b[:len(b)-1]
	}
	return b
}
