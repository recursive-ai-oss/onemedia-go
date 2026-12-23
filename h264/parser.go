package h264

import (
	"bytes"
	"errors"
	"io"

	"recursiveai.org/go/onemedia/internal/bits"
)

// Parser holds the parameter sets of a stream and parses what refers to them.
// The zero value is ready to use.
type Parser struct {
	sps    [32]*SPS
	pps    [256]*PPS
	spsRaw [32][]byte
	ppsRaw [256][]byte
	buf    []byte // unescaped bytes of the unit being parsed
}

// Reset is for a seek: it forgets what belongs to the place in the stream and
// keeps the parameter sets. An H.264 parser carries nothing from one slice to
// the next, so there is nothing to forget.
func (p *Parser) Reset() {}

// SPS returns the sequence parameter set with the given
// seq_parameter_set_id, or nil. The value is not changed by later calls: a new
// set with the same id replaces the pointer.
func (p *Parser) SPS(id int) *SPS {
	if id < 0 || id >= len(p.sps) {
		return nil
	}
	return p.sps[id]
}

// PPS returns the picture parameter set with the given pic_parameter_set_id,
// or nil. The value is not changed by later calls.
func (p *Parser) PPS(id int) *PPS {
	if id < 0 || id >= len(p.pps) {
		return nil
	}
	return p.pps[id]
}

// Add parses a sequence or picture parameter set NAL unit and keeps it in
// place of any earlier one with the same id. A set identical to the one held
// costs nothing. Units of other types are ignored. A picture parameter set
// needs its sequence parameter set to have been added first. On an error the
// sets held are unchanged.
func (p *Parser) Add(n NAL) error {
	if len(n.Data) == 0 {
		return formatError("empty NAL unit")
	}
	switch n.Type {
	case NALSPS:
		for i, raw := range p.spsRaw {
			if p.sps[i] != nil && bytes.Equal(raw, n.Data) {
				return nil
			}
		}
		s, err := ParseSPS(n.Data)
		if err != nil {
			return err
		}
		id := s.ID
		if p.sps[id] != nil {
			// Picture parameter sets were read against the old set.
			for i, q := range p.pps {
				if q != nil && q.SPSID == id {
					p.ppsRaw[i] = p.ppsRaw[i][:0]
				}
			}
		}
		p.sps[id], p.spsRaw[id] = s, append(p.spsRaw[id][:0], n.Data...)
	case NALPPS:
		for i, raw := range p.ppsRaw {
			if p.pps[i] != nil && bytes.Equal(raw, n.Data) {
				return nil
			}
		}
		q, err := p.parsePPS(n.Data)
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
	for _, sets := range [2][][]byte{c.SPS, c.PPS} {
		for _, set := range sets {
			n, err := ParseNAL(set)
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

// unescape returns up to limit bytes of a unit's payload with the emulation
// prevention bytes removed, and whether that is all of it.
func (p *Parser) unescape(data []byte, limit int) ([]byte, bool) {
	src, all := data[1:], true
	if len(src) > limit {
		src, all = src[:limit], false
	}
	p.buf = bits.Unescape(p.buf[:0], src)
	return p.buf, all
}

func pastEnd(err error) bool { return errors.Is(err, io.ErrUnexpectedEOF) }

// RecoveryPoint is the recovery point SEI message (clause D.1.8): a point where
// decoding may start though the picture is not an IDR picture.
type RecoveryPoint struct {
	RecoveryFrameCnt      uint32 // recovery_frame_cnt
	ExactMatch            bool   // exact_match_flag
	BrokenLink            bool   // broken_link_flag
	ChangingSliceGroupIDC uint8  // changing_slice_group_idc
}

// RecoveryPoint looks for a recovery point message in an SEI NAL unit. ok is
// false when the unit has none. Pass the message to [Tracker.RecoveryPoint].
func (p *Parser) RecoveryPoint(n NAL) (rp RecoveryPoint, ok bool, err error) {
	if n.Type != NALSEI || len(n.Data) == 0 {
		return rp, false, nil
	}
	rbsp, _ := p.unescape(n.Data, len(n.Data))
	// Clause 7.3.2.3.1: payload type and size as runs of 0xFF and a last byte.
	// The messages end at rbsp_trailing_bits(), a last byte 0x80; 0x80 elsewhere
	// is payload type 128.
	for len(rbsp) > 0 && rbsp[len(rbsp)-1] == 0 {
		rbsp = rbsp[:len(rbsp)-1]
	}
	for i := 0; i < len(rbsp) && !(rbsp[i] == 0x80 && i == len(rbsp)-1); {
		var v [2]int
		for k := range v {
			for i < len(rbsp) && rbsp[i] == 0xff {
				v[k] += 255
				i++
			}
			if i == len(rbsp) {
				return rp, false, formatError("SEI message ends early")
			}
			v[k] += int(rbsp[i])
			i++
		}
		if v[1] > len(rbsp)-i {
			return rp, false, formatError("SEI payload passes the end of the unit")
		}
		if v[0] == 6 {
			r := bits.NewReader(rbsp[i : i+v[1]])
			rp.RecoveryFrameCnt = r.UEMax(1<<16 - 1)
			rp.ExactMatch = r.Flag()
			rp.BrokenLink = r.Flag()
			rp.ChangingSliceGroupIDC = uint8(r.U(2))
			if r.Err() != nil {
				return RecoveryPoint{}, false, r.Err()
			}
			return rp, true, nil
		}
		i += v[1]
	}
	return rp, false, nil
}
