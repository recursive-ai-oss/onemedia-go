package h265

import (
	"recursiveai.org/go/onemedia/internal/bits"
)

// The SEI payload types of Annex D the package reads.
const (
	seiPicTiming     = 1
	seiRecoveryPoint = 6
)

// seiPayload returns the payload of the first message of type want in a prefix
// SEI unit of layer 0, or nil. It is valid until the parser is next used.
func (p *Parser) seiPayload(n NAL, want int) ([]byte, error) {
	if n.Type != NALPrefixSEI || n.LayerID != 0 || len(n.Data) < 2 {
		return nil, nil
	}
	p.buf = bits.Unescape(p.buf[:0], n.Data[2:])
	rbsp := p.buf
	for len(rbsp) > 0 && rbsp[len(rbsp)-1] == 0 {
		rbsp = rbsp[:len(rbsp)-1]
	}
	// Clause 7.3.5: payload type and size as runs of 0xFF and a last byte.
	// The messages end at rbsp_trailing_bits(), a last byte 0x80.
	for i := 0; i < len(rbsp) && !(rbsp[i] == 0x80 && i == len(rbsp)-1); {
		var v [2]int
		for k := range v {
			for i < len(rbsp) && rbsp[i] == 0xff {
				v[k] += 255
				i++
			}
			if i == len(rbsp) {
				return nil, formatError("SEI message ends early")
			}
			v[k] += int(rbsp[i])
			i++
		}
		if v[1] > len(rbsp)-i {
			return nil, formatError("SEI payload passes the end of the unit")
		}
		if v[0] == want {
			return rbsp[i : i+v[1]], nil
		}
		i += v[1]
	}
	return nil, nil
}

// RecoveryPoint is the recovery point SEI message (clause D.2.8): a point where
// decoding may start though the picture is not an IRAP picture.
type RecoveryPoint struct {
	RecoveryPocCnt int32 // recovery_poc_cnt
	ExactMatch     bool  // exact_match_flag
	BrokenLink     bool  // broken_link_flag
}

// RecoveryPoint looks for a recovery point message in a prefix SEI unit. ok is
// false when the unit has none. Pass the message to [Tracker.RecoveryPoint].
func (p *Parser) RecoveryPoint(n NAL) (rp RecoveryPoint, ok bool, err error) {
	b, err := p.seiPayload(n, seiRecoveryPoint)
	if b == nil {
		return rp, false, err
	}
	r := bits.NewReader(b)
	rp.RecoveryPocCnt = r.SERange(-1<<15, 1<<15-1)
	rp.ExactMatch = r.Flag()
	rp.BrokenLink = r.Flag()
	if r.Err() != nil {
		return RecoveryPoint{}, false, r.Err()
	}
	return rp, true, nil
}

// PicTiming is the frame and field part of the picture timing SEI message
// (clause D.2.3), which says how to show the picture (Table D.2).
type PicTiming struct {
	PicStruct      uint8 // pic_struct
	SourceScanType uint8 // source_scan_type
	Duplicate      bool  // duplicate_flag
}

// PicTiming looks for a picture timing message in a prefix SEI unit of a
// picture using s. ok is false when the unit has none or s does not say the
// message carries these elements (frame_field_info_present_flag). Pass the
// message to [Tracker.PicTiming].
func (p *Parser) PicTiming(n NAL, s *SPS) (pt PicTiming, ok bool, err error) {
	if s == nil || !s.VUI.FrameFieldInfoPresent {
		return pt, false, nil
	}
	b, err := p.seiPayload(n, seiPicTiming)
	if b == nil {
		return pt, false, err
	}
	r := bits.NewReader(b)
	pt.PicStruct = uint8(r.U(4))
	pt.SourceScanType = uint8(r.U(2))
	pt.Duplicate = r.Flag()
	if r.Err() != nil {
		return PicTiming{}, false, r.Err()
	}
	return pt, true, nil
}
