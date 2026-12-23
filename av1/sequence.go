package av1

import (
	"errors"
	"fmt"

	"recursiveai.org/go/onemedia/internal/bits"
)

// The values of seq_force_screen_content_tools and seq_force_integer_mv that
// leave the choice to each frame.
const (
	SelectScreenContentTools = 2
	SelectIntegerMV          = 2
)

// MaxOperatingPoints is the largest number of operating points a sequence
// header can give.
const MaxOperatingPoints = 32

// ColorConfig is color_config() (clause 5.5.2).
type ColorConfig struct {
	HighBitdepth                bool
	TwelveBit                   bool
	MonoChrome                  bool
	ColorDescriptionPresentFlag bool
	ColorPrimaries              uint8 // 2, unspecified, when not sent
	TransferCharacteristics     uint8 // 2 when not sent
	MatrixCoefficients          uint8 // 2 when not sent
	ColorRange                  bool  // full range
	SubsamplingX, SubsamplingY  uint8
	ChromaSamplePosition        uint8
	SeparateUVDeltaQ            bool
}

// TimingInfo is timing_info() (clause 5.5.3).
type TimingInfo struct {
	NumUnitsInDisplayTick    uint32
	TimeScale                uint32
	EqualPictureInterval     bool
	NumTicksPerPictureMinus1 uint32
}

// DecoderModelInfo is decoder_model_info() (clause 5.5.4).
type DecoderModelInfo struct {
	BufferDelayLengthMinus1           uint8
	NumUnitsInDecodingTick            uint32
	BufferRemovalTimeLengthMinus1     uint8
	FramePresentationTimeLengthMinus1 uint8
}

// OperatingPoint is what a sequence header says of one operating point.
type OperatingPoint struct {
	IDC                               uint16 // operating_point_idc
	SeqLevelIdx                       uint8
	SeqTier                           uint8
	DecoderModelPresentForThisOp      bool
	DecoderBufferDelay                uint32
	EncoderBufferDelay                uint32
	LowDelayModeFlag                  bool
	InitialDisplayDelayPresentForThis bool // initial_display_delay_present_for_this_op
	InitialDisplayDelayMinus1         uint8
}

// SequenceHeader is sequence_header_obu() (clause 5.5.1).
type SequenceHeader struct {
	SeqProfile                uint8
	StillPicture              bool
	ReducedStillPictureHeader bool

	TimingInfoPresentFlag          bool
	TimingInfo                     TimingInfo
	DecoderModelInfoPresentFlag    bool
	DecoderModelInfo               DecoderModelInfo
	InitialDisplayDelayPresentFlag bool
	OperatingPointsCntMinus1       uint8
	OperatingPoints                [MaxOperatingPoints]OperatingPoint

	FrameWidthBitsMinus1  uint8
	FrameHeightBitsMinus1 uint8
	MaxFrameWidthMinus1   uint32
	MaxFrameHeightMinus1  uint32

	FrameIDNumbersPresentFlag     bool
	DeltaFrameIDLengthMinus2      uint8
	AdditionalFrameIDLengthMinus1 uint8

	Use128x128Superblock     bool
	EnableFilterIntra        bool
	EnableIntraEdgeFilter    bool
	EnableInterintraCompound bool
	EnableMaskedCompound     bool
	EnableWarpedMotion       bool
	EnableDualFilter         bool
	EnableOrderHint          bool
	EnableJntComp            bool
	EnableRefFrameMVs        bool

	SeqChooseScreenContentTools bool
	SeqForceScreenContentTools  uint8
	SeqChooseIntegerMV          bool
	SeqForceIntegerMV           uint8
	OrderHintBitsMinus1         uint8

	EnableSuperres    bool
	EnableCdef        bool
	EnableRestoration bool

	ColorConfig ColorConfig

	FilmGrainParamsPresent bool
}

// MaxFrameWidth is max_frame_width_minus_1 plus one.
func (s *SequenceHeader) MaxFrameWidth() int { return int(s.MaxFrameWidthMinus1) + 1 }

// MaxFrameHeight is max_frame_height_minus_1 plus one.
func (s *SequenceHeader) MaxFrameHeight() int { return int(s.MaxFrameHeightMinus1) + 1 }

// BitDepth is BitDepth: 8, 10 or 12.
func (s *SequenceHeader) BitDepth() int {
	switch {
	case s.ColorConfig.TwelveBit:
		return 12
	case s.ColorConfig.HighBitdepth:
		return 10
	}
	return 8
}

// NumPlanes is NumPlanes: 1 for monochrome video, else 3.
func (s *SequenceHeader) NumPlanes() int {
	if s.ColorConfig.MonoChrome {
		return 1
	}
	return 3
}

// OrderHintBits is OrderHintBits, 0 without order hints.
func (s *SequenceHeader) OrderHintBits() int {
	if !s.EnableOrderHint {
		return 0
	}
	return int(s.OrderHintBitsMinus1) + 1
}

// FrameIDLength is idLen of clause 5.9.2, the bits of a frame identifier, or 0
// without frame identifiers.
func (s *SequenceHeader) FrameIDLength() int {
	if !s.FrameIDNumbersPresentFlag {
		return 0
	}
	return int(s.AdditionalFrameIDLengthMinus1) + int(s.DeltaFrameIDLengthMinus2) + 3
}

// RelativeDist is get_relative_dist() of clause 5.9.3, the distance from order
// hint b to order hint a.
func (s *SequenceHeader) RelativeDist(a, b int) int {
	if !s.EnableOrderHint {
		return 0
	}
	diff := a - b
	m := 1 << (s.OrderHintBits() - 1)
	return (diff & (m - 1)) - (diff & m)
}

// Supported returns nil for the Main profile, 4:2:0 or monochrome at 8 or 10
// bits. Monochrome counts because it is part of that profile; a decoder that
// cannot do it tests ColorConfig.MonoChrome. Otherwise the error wraps
// errors.ErrUnsupported and says why. Parsing and tracking work either way.
func (s *SequenceHeader) Supported() error {
	return supported(s.SeqProfile, s.BitDepth())
}

func supported(profile uint8, depth int) error {
	switch {
	case profile != 0:
		return fmt.Errorf("av1: seq_profile %d: %w", profile, errors.ErrUnsupported)
	case depth > 10:
		return fmt.Errorf("av1: %d-bit video: %w", depth, errors.ErrUnsupported)
	}
	return nil
}

// ParseSequenceHeader reads the payload of a sequence header OBU.
func ParseSequenceHeader(payload []byte) (*SequenceHeader, error) {
	s := new(SequenceHeader)
	if err := parseSequence(payload, s); err != nil {
		return nil, err
	}
	return s, nil
}

func parseSequence(payload []byte, s *SequenceHeader) error {
	r := bits.NewReader(payload)
	*s = SequenceHeader{}
	s.SeqProfile = uint8(r.U(3))
	if s.SeqProfile > 2 {
		return formatError("seq_profile %d is reserved", s.SeqProfile)
	}
	s.StillPicture = r.Flag()
	s.ReducedStillPictureHeader = r.Flag()
	if s.ReducedStillPictureHeader {
		s.OperatingPoints[0].SeqLevelIdx = uint8(r.U(5))
	} else {
		s.TimingInfoPresentFlag = r.Flag()
		if s.TimingInfoPresentFlag {
			t := &s.TimingInfo
			t.NumUnitsInDisplayTick = r.U(32)
			t.TimeScale = r.U(32)
			t.EqualPictureInterval = r.Flag()
			if t.EqualPictureInterval {
				t.NumTicksPerPictureMinus1 = r.UVLC()
			}
			s.DecoderModelInfoPresentFlag = r.Flag()
			if s.DecoderModelInfoPresentFlag {
				d := &s.DecoderModelInfo
				d.BufferDelayLengthMinus1 = uint8(r.U(5))
				d.NumUnitsInDecodingTick = r.U(32)
				d.BufferRemovalTimeLengthMinus1 = uint8(r.U(5))
				d.FramePresentationTimeLengthMinus1 = uint8(r.U(5))
			}
		}
		s.InitialDisplayDelayPresentFlag = r.Flag()
		s.OperatingPointsCntMinus1 = uint8(r.U(5))
		for i := 0; i <= int(s.OperatingPointsCntMinus1); i++ {
			op := &s.OperatingPoints[i]
			op.IDC = uint16(r.U(12))
			op.SeqLevelIdx = uint8(r.U(5))
			if op.SeqLevelIdx > 7 {
				op.SeqTier = uint8(r.U(1))
			}
			if s.DecoderModelInfoPresentFlag {
				op.DecoderModelPresentForThisOp = r.Flag()
				if op.DecoderModelPresentForThisOp {
					n := int(s.DecoderModelInfo.BufferDelayLengthMinus1) + 1
					op.DecoderBufferDelay = r.U(n)
					op.EncoderBufferDelay = r.U(n)
					op.LowDelayModeFlag = r.Flag()
				}
			}
			if s.InitialDisplayDelayPresentFlag {
				op.InitialDisplayDelayPresentForThis = r.Flag()
				if op.InitialDisplayDelayPresentForThis {
					op.InitialDisplayDelayMinus1 = uint8(r.U(4))
				}
			}
		}
	}
	s.FrameWidthBitsMinus1 = uint8(r.U(4))
	s.FrameHeightBitsMinus1 = uint8(r.U(4))
	s.MaxFrameWidthMinus1 = r.U(int(s.FrameWidthBitsMinus1) + 1)
	s.MaxFrameHeightMinus1 = r.U(int(s.FrameHeightBitsMinus1) + 1)
	if !s.ReducedStillPictureHeader {
		s.FrameIDNumbersPresentFlag = r.Flag()
	}
	if s.FrameIDNumbersPresentFlag {
		s.DeltaFrameIDLengthMinus2 = uint8(r.U(4))
		s.AdditionalFrameIDLengthMinus1 = uint8(r.U(3))
		if s.FrameIDLength() > 16 {
			return formatError("frame identifiers of %d bits", s.FrameIDLength())
		}
	}
	s.Use128x128Superblock = r.Flag()
	s.EnableFilterIntra = r.Flag()
	s.EnableIntraEdgeFilter = r.Flag()
	s.SeqForceScreenContentTools = SelectScreenContentTools
	s.SeqForceIntegerMV = SelectIntegerMV
	if !s.ReducedStillPictureHeader {
		s.EnableInterintraCompound = r.Flag()
		s.EnableMaskedCompound = r.Flag()
		s.EnableWarpedMotion = r.Flag()
		s.EnableDualFilter = r.Flag()
		s.EnableOrderHint = r.Flag()
		if s.EnableOrderHint {
			s.EnableJntComp = r.Flag()
			s.EnableRefFrameMVs = r.Flag()
		}
		s.SeqChooseScreenContentTools = r.Flag()
		if !s.SeqChooseScreenContentTools {
			s.SeqForceScreenContentTools = uint8(r.U(1))
		}
		if s.SeqForceScreenContentTools > 0 {
			s.SeqChooseIntegerMV = r.Flag()
			if !s.SeqChooseIntegerMV {
				s.SeqForceIntegerMV = uint8(r.U(1))
			}
		}
		if s.EnableOrderHint {
			s.OrderHintBitsMinus1 = uint8(r.U(3))
		}
	}
	s.EnableSuperres = r.Flag()
	s.EnableCdef = r.Flag()
	s.EnableRestoration = r.Flag()
	s.colorConfig(&r)
	s.FilmGrainParamsPresent = r.Flag()
	if err := r.Err(); err != nil {
		return fmt.Errorf("av1: sequence header: %w", err)
	}
	return nil
}

// Code points of ISO/IEC 23091-4 that color_config() tests.
const (
	cpBT709       = 1
	cpUnspecified = 2
	tcSRGB        = 13
	mcIdentity    = 0
)

func (s *SequenceHeader) colorConfig(r *bits.Reader) {
	c := &s.ColorConfig
	c.HighBitdepth = r.Flag()
	if s.SeqProfile == 2 && c.HighBitdepth {
		c.TwelveBit = r.Flag()
	}
	if s.SeqProfile != 1 {
		c.MonoChrome = r.Flag()
	}
	c.ColorDescriptionPresentFlag = r.Flag()
	c.ColorPrimaries, c.TransferCharacteristics, c.MatrixCoefficients = cpUnspecified, cpUnspecified, cpUnspecified
	if c.ColorDescriptionPresentFlag {
		c.ColorPrimaries = uint8(r.U(8))
		c.TransferCharacteristics = uint8(r.U(8))
		c.MatrixCoefficients = uint8(r.U(8))
	}
	if c.MonoChrome {
		c.ColorRange = r.Flag()
		c.SubsamplingX, c.SubsamplingY = 1, 1
		return
	}
	if c.ColorPrimaries == cpBT709 && c.TransferCharacteristics == tcSRGB && c.MatrixCoefficients == mcIdentity {
		c.ColorRange = true
	} else {
		c.ColorRange = r.Flag()
		switch {
		case s.SeqProfile == 0:
			c.SubsamplingX, c.SubsamplingY = 1, 1
		case s.SeqProfile == 1:
		case c.TwelveBit:
			c.SubsamplingX = uint8(r.U(1))
			if c.SubsamplingX != 0 {
				c.SubsamplingY = uint8(r.U(1))
			}
		default:
			c.SubsamplingX = 1
		}
		if c.SubsamplingX != 0 && c.SubsamplingY != 0 {
			c.ChromaSamplePosition = uint8(r.U(2))
		}
	}
	c.SeparateUVDeltaQ = r.Flag()
}
