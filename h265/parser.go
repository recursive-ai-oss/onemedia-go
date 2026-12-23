package h265

import "bytes"

// Parser holds the parameter sets of a stream and parses what refers to them.
// The zero value is ready to use.
type Parser struct {
	vps    [16]*VPS
	sps    [16]*SPS
	pps    [64]*PPS
	vpsRaw [16][]byte
	spsRaw [16][]byte
	ppsRaw [64][]byte
	buf    []byte // unescaped bytes of the unit being parsed

	// The last independent slice segment header, which dependent segments
	// continue, and the tile scan address of the last segment of its slice
	// read. haveIndep is false once the slice can no longer be continued.
	indep     SliceHeader
	lastAddr  int
	haveIndep bool
}

// StartPacket tells the parser that the NAL units of another packet, or access
// unit, follow: a dependent slice segment then needs the slice it continues
// among them, and otherwise [Parser.ParseSlice] returns [ErrMissingSlice].
// Call it before each packet of a container; with a byte stream, call it at
// each picture boundary found in it. Without the call a dependent segment
// whose picture lost its first slices can take the values of a slice of an
// earlier picture, when its address is higher than that of the last segment
// read; a caller who never calls StartPacket loses only this protection.
// A slice lost between two others of one picture is not detected either way:
// the headers do not say where a slice segment ends.
func (p *Parser) StartPacket() { p.haveIndep = false }

// Reset is for a seek: it keeps the parameter sets and forgets the slice that
// a dependent slice segment would continue, as [Parser.StartPacket] does.
func (p *Parser) Reset() { p.haveIndep = false }

// VPS returns the video parameter set with the given id, or nil.
func (p *Parser) VPS(id int) *VPS {
	if id < 0 || id >= len(p.vps) {
		return nil
	}
	return p.vps[id]
}

// SPS returns the sequence parameter set with the given
// sps_seq_parameter_set_id, or nil. The value is not changed by later calls: a
// new set with the same id replaces the pointer.
func (p *Parser) SPS(id int) *SPS {
	if id < 0 || id >= len(p.sps) {
		return nil
	}
	return p.sps[id]
}

// PPS returns the picture parameter set with the given
// pps_pic_parameter_set_id, or nil. The value is not changed by later calls.
func (p *Parser) PPS(id int) *PPS {
	if id < 0 || id >= len(p.pps) {
		return nil
	}
	return p.pps[id]
}

// held reports whether one of the sets kept came from data.
func held(raw [][]byte, data []byte) bool {
	for _, b := range raw {
		if bytes.Equal(b, data) {
			return true
		}
	}
	return false
}

// Add parses a video, sequence or picture parameter set NAL unit and keeps it
// in place of any earlier one with the same id. A set identical to one held
// costs nothing. Units of other types, and of layers above 0, are ignored. On
// an error the sets held are unchanged.
func (p *Parser) Add(n NAL) error {
	if n.LayerID != 0 || len(n.Data) < 2 {
		return nil
	}
	switch n.Type {
	case NALVPS:
		if held(p.vpsRaw[:], n.Data) {
			return nil
		}
		v, err := ParseVPS(n.Data)
		if err != nil {
			return err
		}
		p.vps[v.ID], p.vpsRaw[v.ID] = v, append(p.vpsRaw[v.ID][:0], n.Data...)
	case NALSPS:
		if held(p.spsRaw[:], n.Data) {
			return nil
		}
		s, err := ParseSPS(n.Data)
		if err != nil {
			return err
		}
		p.sps[s.ID], p.spsRaw[s.ID] = s, append(p.spsRaw[s.ID][:0], n.Data...)
	case NALPPS:
		if held(p.ppsRaw[:], n.Data) {
			return nil
		}
		q, err := ParsePPS(n.Data)
		if err != nil {
			return err
		}
		p.pps[q.ID], p.ppsRaw[q.ID] = q, append(p.ppsRaw[q.ID][:0], n.Data...)
	}
	return nil
}

// AddConfig adds the parameter sets of a configuration record. It returns the
// first error, after adding every set it can.
func (p *Parser) AddConfig(c Config) error {
	var first error
	for _, a := range c.Arrays {
		for _, unit := range a.Units {
			n, err := ParseNAL(unit)
			if err == nil {
				err = p.Add(n)
			}
			if err != nil && first == nil {
				first = err
			}
		}
	}
	return first
}
