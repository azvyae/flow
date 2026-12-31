#!/usr/bin/env bash
# Regenerates the tag fixtures in this folder. They are committed, so tests
# need neither tool; run this only to add or change a fixture.
#
# Needs ffmpeg and Python 3 with Mutagen (https://mutagen.readthedocs.io):
#   python3 -m pip install --target /some/dir mutagen
#   PYTHONPATH=/some/dir ./generate.sh
#
# Two independent writers are used on purpose: ffmpeg writes the files and the
# plain tags, Mutagen (the library behind MusicBrainz Picard) rewrites the
# multi-valued ones. The reader is then checked against both.
set -euo pipefail
cd "$(dirname "$0")"

tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT

ffmpeg -v error -y -f lavfi -i color=c=red:s=16x16 -frames:v 1 "$tmp/cover.jpg"
ffmpeg -v error -y -f lavfi -i color=c=blue:s=16x16 -frames:v 1 "$tmp/cover.png"

meta=(-metadata title="Sång Ünïcode" -metadata artist="Björk" -metadata album="Vespertine"
  -metadata album_artist="Björk" -metadata track="3/12" -metadata disc="1/2"
  -metadata date="2001-08-27" -metadata genre="Electronic" -metadata compilation="1")
src=(-f lavfi -i "sine=frequency=440:sample_rate=8000:duration=0.1")
src44=(-f lavfi -i "sine=frequency=440:sample_rate=44100:duration=0.1")
pic=(-map 0:a -map 1:v -c:v copy -disposition:v attached_pic)
bitexact=(-fflags +bitexact -flags:a +bitexact)

ffmpeg -v error -y "${src[@]}" -i "$tmp/cover.jpg" "${pic[@]}" -c:a flac "${bitexact[@]}" "${meta[@]}" ffmpeg.flac
ffmpeg -v error -y "${src44[@]}" -i "$tmp/cover.jpg" -map 0:a -map 1:v -c:v copy -c:a libmp3lame -b:a 32k -id3v2_version 3 "${bitexact[@]}" "${meta[@]}" ffmpeg-v23.mp3
ffmpeg -v error -y "${src44[@]}" -i "$tmp/cover.jpg" -map 0:a -map 1:v -c:v copy -c:a libmp3lame -b:a 32k -id3v2_version 4 "${bitexact[@]}" "${meta[@]}" ffmpeg-v24.mp3
ffmpeg -v error -y "${src44[@]}" -i "$tmp/cover.jpg" "${pic[@]}" -c:a aac -b:a 32k "${bitexact[@]}" "${meta[@]}" ffmpeg-aac.m4a
ffmpeg -v error -y "${src[@]}" -i "$tmp/cover.png" "${pic[@]}" -c:a alac "${bitexact[@]}" "${meta[@]}" ffmpeg-alac.m4a
ffmpeg -v error -y "${src44[@]}" -c:a libvorbis -q:a 0 "${bitexact[@]}" "${meta[@]}" ffmpeg.ogg
ffmpeg -v error -y "${src[@]}" -c:a libopus -b:a 12k "${bitexact[@]}" "${meta[@]}" ffmpeg.opus
ffmpeg -v error -y "${src[@]}" -c:a pcm_s16le "${bitexact[@]}" "${meta[@]}" ffmpeg.wav
ffmpeg -v error -y "${src[@]}" -c:a pcm_s16be -write_id3v2 1 "${bitexact[@]}" "${meta[@]}" ffmpeg.aiff

python3 generate.py "$tmp/cover.jpg"
du -cb ./*.flac ./*.mp3 ./*.m4a ./*.ogg ./*.opus ./*.wav ./*.aiff | tail -1
