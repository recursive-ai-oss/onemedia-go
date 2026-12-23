// Package mp4 reads MP4 and QuickTime files (ISO/IEC 14496-12): MP4, M4A, M4V
// and MOV, plain or fragmented. Most programs use the parent package,
// onemedia, which detects the container; use this one to link no other format
// or to see the edit lists and sample tables as stored.
//
// Edit lists are applied to packet times. Edits that only move forward through
// the media are honoured, empty edits included; a list that goes back in the
// media, holds a frame or changes speed is applied as far as that point, and
// speed is ignored. Gapless trimming comes from the edit list or, for a track
// without one, from the iTunSMPB tag, and for Opus from its pre-skip.
//
// The tag counts frames of the AAC core and leaves out the delay of spectral
// band replication (SBR). When the AudioSpecificConfig declares SBR, 481 core
// frames (962 at the output rate) are added to the tag's priming and taken from
// its padding, so the presented length stays what the tag says. Where the
// padding is shorter than that, nothing is trimmed from the end and the track
// is shorter by the difference: that audio would need another access unit to
// come out of the decoder. A stream whose configuration does not declare SBR
// is read as plain AAC.
//
// A track whose sample description changes part way keeps the first one's
// codec and configuration.
//
// Open takes options, and the readers give tracks, packets and errors, of the
// types of the container package.
package mp4
