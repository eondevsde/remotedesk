package agent

// h264Headers mantiene la última SPS/PPS vistas en el flujo H.264 y las
// antepone a cada IDR que no las traiga. Algunos encoders (p. ej. AMF) solo
// emiten SPS/PPS al principio del flujo; sin esto, un visor que se conecta más
// tarde (o el primero, si sus primeros access units se pierden antes de que el
// track esté enlazado) nunca podría decodificar.
type h264Headers struct {
	sps []byte // NAL completo con prefijo Annex-B de 4 bytes
	pps []byte
}

var startCode4 = []byte{0x00, 0x00, 0x00, 0x01}

// process devuelve el access unit a enviar: el mismo (si ya trae SPS y PPS, o
// si no es un IDR) o el AU con SPS+PPS antepuestas.
func (h *h264Headers) process(au []byte) []byte {
	var hasSPS, hasPPS, hasIDR bool
	forEachNAL(au, func(nal []byte) {
		if len(nal) == 0 {
			return
		}
		switch nal[0] & 0x1F {
		case 7:
			hasSPS = true
			h.sps = append(append([]byte(nil), startCode4...), nal...)
		case 8:
			hasPPS = true
			h.pps = append(append([]byte(nil), startCode4...), nal...)
		case 5:
			hasIDR = true
		}
	})
	if !hasIDR || (hasSPS && hasPPS) || h.sps == nil || h.pps == nil {
		return au
	}
	out := make([]byte, 0, len(h.sps)+len(h.pps)+len(au))
	out = append(out, h.sps...)
	out = append(out, h.pps...)
	out = append(out, au...)
	return out
}

// forEachNAL recorre los NAL units de un access unit Annex-B (prefijos de 3 o
// 4 bytes) y llama a fn con cada NAL sin el prefijo.
func forEachNAL(au []byte, fn func(nal []byte)) {
	i := 0
	for i+2 < len(au) {
		if au[i] == 0 && au[i+1] == 0 && au[i+2] == 1 {
			nalStart := i + 3
			// Buscar el siguiente prefijo 00 00 01 a partir de nalStart.
			j := nalStart
			next := len(au)
			for j+2 < len(au) {
				if au[j] == 0 && au[j+1] == 0 && au[j+2] == 1 {
					next = j
					break
				}
				j++
			}
			end := next
			// Quitar ceros de relleno del final (posibles 00 00 00 01).
			for end > nalStart && au[end-1] == 0 {
				end--
			}
			fn(au[nalStart:end])
			i = next
			continue
		}
		i++
	}
}
