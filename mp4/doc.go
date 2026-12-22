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
// A track whose sample description changes part way keeps the first one's
// codec and configuration.
package mp4
