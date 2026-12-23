#!/bin/sh
# Makes the benchmark inputs in data/ (or $1) with ffmpeg, from its own test
# picture and tone sources, and ffprobe's list of each container's packets,
# which the correctness test compares every reader against.
set -eu
D=${1:-$(dirname "$0")/data}
mkdir -p "$D"
cd "$D"
ff() { ffmpeg -nostdin -v error -y -threads 1 "$@"; }

# Twenty minutes at 30 frames a second, a minute of it encoded and then
# repeated: 36000 video packets and as many again of audio.
V=testsrc2=size=320x180:rate=30:duration=60
A=aevalsrc=exprs='0.2*sin(2*PI*330*t)+0.1*(random(0)-0.5)':sample_rate=48000:duration=60:channel_layout=mono
ff -f lavfi -i $V -f lavfi -i "$A" -c:v libx264 -preset veryfast -g 60 -bf 2 -pix_fmt yuv420p \
	-c:a aac -ac 2 -b:a 96k one.mp4
ff -f lavfi -i $V -f lavfi -i "$A" -c:v libvpx-vp9 -deadline realtime -cpu-used 8 -g 60 -b:v 300k \
	-pix_fmt yuv420p -c:a libopus -ac 2 -b:a 96k one.webm
repeat_to() { src=$1; shift; ff -stream_loop 19 -i "$src" -map 0 -c copy "$@"; }
repeat_to one.mp4 -movflags +faststart mp4-h264-aac.mp4
repeat_to one.mp4 -movflags +frag_keyframe+empty_moov+default_base_moof mp4-fragmented.mp4
repeat_to one.mp4 mkv-h264-aac.mkv
repeat_to one.webm webm-vp9-opus.webm

# 1080p at 60 frames a second, for the header parsing rows.
H=testsrc2=size=1920x1080:rate=60:duration=5
ff -f lavfi -i $H -c:v libx264 -preset veryfast -g 120 -bf 3 -pix_fmt yuv420p headers-h264.mp4
ff -f lavfi -i $H -c:v libx265 -preset ultrafast -x265-params log-level=error:pools=1:frame-threads=1 \
	-g 120 -pix_fmt yuv420p headers-h265.mp4
ff -f lavfi -i $H -c:v libvpx-vp9 -deadline realtime -cpu-used 8 -g 120 -b:v 4M -pix_fmt yuv420p headers-vp9.webm
# AV1, once the package is there:
# ff -f lavfi -i $H -c:v libsvtav1 -preset 10 -g 120 -pix_fmt yuv420p headers-av1.mp4

for f in mp4-*.mp4 *.mkv webm-*.webm; do
	ffprobe -v error -show_data_hash MD5 -show_entries packet=stream_index,pts_time,size,flags,data_hash \
		-of compact=p=0 "$f" >"$f.packets"
done
rm one.mp4 one.webm
echo done >complete
