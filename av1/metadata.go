package av1

import (
	"fmt"

	"recursiveai.org/go/onemedia/internal/bits"
)

// The values of metadata_type (clause 6.7.1).
const (
	MetadataHDRCLL      = 1
	MetadataHDRMDCV     = 2
	MetadataScalability = 3
	MetadataITUTT35     = 4
	MetadataTimecode    = 5
)

// HDRContentLight is metadata_hdr_cll().
type HDRContentLight struct {
	MaxCLL, MaxFALL uint16
}

// HDRMasteringDisplay is metadata_hdr_mdcv(). Chromaticities are 0.16 fixed
// point, LuminanceMax is 24.8 and LuminanceMin 18.14.
type HDRMasteringDisplay struct {
	PrimaryChromaticityX    [3]uint16
	PrimaryChromaticityY    [3]uint16
	WhitePointChromaticityX uint16
	WhitePointChromaticityY uint16
	LuminanceMax            uint32
	LuminanceMin            uint32
}

// ITUTT35 is metadata_itut_t35().
type ITUTT35 struct {
	CountryCode              uint8
	CountryCodeExtensionByte uint8  // sent when CountryCode is 0xFF
	Payload                  []byte // itu_t_t35_payload_bytes, a view of the OBU
}

// Timecode is metadata_timecode().
type Timecode struct {
	CountingType      uint8
	FullTimestampFlag bool
	DiscontinuityFlag bool
	CntDroppedFlag    bool
	NFrames           uint16
	SecondsFlag       bool
	MinutesFlag       bool
	HoursFlag         bool
	SecondsValue      uint8
	MinutesValue      uint8
	HoursValue        uint8
	TimeOffsetLength  uint8
	TimeOffsetValue   uint32
}

// TemporalGroupPicture is one picture of a scalability structure's temporal
// group.
type TemporalGroupPicture struct {
	TemporalID                  uint8
	TemporalSwitchingUpPoint    bool
	SpatialSwitchingUpPointFlag bool
	RefCnt                      uint8
	RefPicDiff                  [7]uint8
}

// Scalability is metadata_scalability() with its scalability_structure().
type Scalability struct {
	ScalabilityModeIDC uint8
	// The rest is sent for the mode SCALABILITY_SS (14).
	SpatialLayersCntMinus1              uint8
	SpatialLayerDimensionsPresentFlag   bool
	SpatialLayerDescriptionPresentFlag  bool
	TemporalGroupDescriptionPresentFlag bool
	SpatialLayerMaxWidth                [4]uint16
	SpatialLayerMaxHeight               [4]uint16
	SpatialLayerRefID                   [4]uint8
	TemporalGroup                       []TemporalGroupPicture
}

const scalabilitySS = 14

// Metadata is the contents of a metadata OBU. Type says which field is set;
// types the specification does not define set none.
type Metadata struct {
	Type             uint32 // metadata_type
	HDRContentLight  HDRContentLight
	MasteringDisplay HDRMasteringDisplay
	ITUTT35          ITUTT35
	Timecode         Timecode
	Scalability      *Scalability
}

// ParseMetadata reads the payload of a metadata OBU (clause 5.8). Only a
// scalability structure allocates.
func ParseMetadata(payload []byte) (Metadata, error) {
	var m Metadata
	r := bits.NewReader(payload)
	m.Type = r.LEB128()
	switch m.Type {
	case MetadataHDRCLL:
		m.HDRContentLight.MaxCLL = uint16(r.U(16))
		m.HDRContentLight.MaxFALL = uint16(r.U(16))
	case MetadataHDRMDCV:
		d := &m.MasteringDisplay
		for i := range 3 {
			d.PrimaryChromaticityX[i] = uint16(r.U(16))
			d.PrimaryChromaticityY[i] = uint16(r.U(16))
		}
		d.WhitePointChromaticityX = uint16(r.U(16))
		d.WhitePointChromaticityY = uint16(r.U(16))
		d.LuminanceMax = r.U(32)
		d.LuminanceMin = r.U(32)
	case MetadataITUTT35:
		t := &m.ITUTT35
		t.CountryCode = uint8(r.U(8))
		if t.CountryCode == 0xFF {
			t.CountryCodeExtensionByte = uint8(r.U(8))
		}
		if r.Err() == nil {
			// Clause 6.7.2: the payload ends before the trailing bits, the
			// last byte that is not zero.
			rest := payload[r.Pos()/8:]
			end := len(rest)
			for end > 0 && rest[end-1] == 0 {
				end--
			}
			t.Payload = rest[:max(end-1, 0)]
		}
	case MetadataScalability:
		s := &Scalability{ScalabilityModeIDC: uint8(r.U(8))}
		m.Scalability = s
		if s.ScalabilityModeIDC == scalabilitySS {
			s.structure(&r)
		}
	case MetadataTimecode:
		t := &m.Timecode
		t.CountingType = uint8(r.U(5))
		t.FullTimestampFlag = r.Flag()
		t.DiscontinuityFlag = r.Flag()
		t.CntDroppedFlag = r.Flag()
		t.NFrames = uint16(r.U(9))
		if t.FullTimestampFlag {
			t.SecondsValue = uint8(r.U(6))
			t.MinutesValue = uint8(r.U(6))
			t.HoursValue = uint8(r.U(5))
		} else if t.SecondsFlag = r.Flag(); t.SecondsFlag {
			t.SecondsValue = uint8(r.U(6))
			if t.MinutesFlag = r.Flag(); t.MinutesFlag {
				t.MinutesValue = uint8(r.U(6))
				if t.HoursFlag = r.Flag(); t.HoursFlag {
					t.HoursValue = uint8(r.U(5))
				}
			}
		}
		t.TimeOffsetLength = uint8(r.U(5))
		if t.TimeOffsetLength > 0 {
			t.TimeOffsetValue = r.U(int(t.TimeOffsetLength))
		}
	}
	if err := r.Err(); err != nil {
		return Metadata{}, fmt.Errorf("av1: metadata: %w", err)
	}
	return m, nil
}

func (s *Scalability) structure(r *bits.Reader) {
	s.SpatialLayersCntMinus1 = uint8(r.U(2))
	s.SpatialLayerDimensionsPresentFlag = r.Flag()
	s.SpatialLayerDescriptionPresentFlag = r.Flag()
	s.TemporalGroupDescriptionPresentFlag = r.Flag()
	r.Skip(3)
	n := int(s.SpatialLayersCntMinus1) + 1
	if s.SpatialLayerDimensionsPresentFlag {
		for i := range n {
			s.SpatialLayerMaxWidth[i] = uint16(r.U(16))
			s.SpatialLayerMaxHeight[i] = uint16(r.U(16))
		}
	}
	if s.SpatialLayerDescriptionPresentFlag {
		for i := range n {
			s.SpatialLayerRefID[i] = uint8(r.U(8))
		}
	}
	if s.TemporalGroupDescriptionPresentFlag {
		size := int(r.U(8))
		for i := 0; i < size && r.Err() == nil; i++ {
			var p TemporalGroupPicture
			p.TemporalID = uint8(r.U(3))
			p.TemporalSwitchingUpPoint = r.Flag()
			p.SpatialSwitchingUpPointFlag = r.Flag()
			p.RefCnt = uint8(r.U(3))
			for j := range int(p.RefCnt) {
				p.RefPicDiff[j] = uint8(r.U(8))
			}
			s.TemporalGroup = append(s.TemporalGroup, p)
		}
	}
}
