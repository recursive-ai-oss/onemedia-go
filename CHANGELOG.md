# Changelog

## 1.0.0 (unreleased)

The first release.

- Reads MP4, M4A, M4V, MOV, fragmented MP4, Matroska and WebM: tracks, packets
  with their times, and seeking.
- Applies edit lists, encoder delay and padding, and reports what to drop after
  decoding.
- Gives codec settings in one form per codec whatever the container.
- Parses H.264, H.265, AV1 and VP9 headers and tracks reference pictures and
  output order for hardware decoders.
- Limits on tracks, samples, fragments, packet size and header size.
- Pure Go with no dependencies; Go 1.24 or later.
