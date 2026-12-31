#!/usr/bin/env bash
# Regenerates the audio fixtures in this folder with ffmpeg (8.x) and writes
# manifest.txt with the SHA-256 of the PCM each lossless file must decode to.
# The tests only read the files and the manifest; they never run ffmpeg.
#
#   internal/audio/testdata/gen.sh
#
# Signals are two sines per channel plus white noise, so that every bit of
# the sample is in use and a swapped or shifted channel is caught.
set -euo pipefail

here="$(cd "$(dirname "$0")" && pwd)"
work="$(mktemp -d "${TMPDIR:-/tmp}/swara-fixtures.XXXXXX")"
trap 'rm -rf "$work"' EXIT
ff() { ffmpeg -hide_banner -loglevel error -nostdin -y "$@"; }
bitexact=(-bitexact -fflags +bitexact -map_metadata -1)

cd "$here"
rm -f ./*.flac ./*.m4a ./*.wav ./*.aif ./*.aifc ./*.mp3 ./*.ogg ./*.opus ./*.aac manifest.txt

# master NAME RATE BITS CHANNELS SECONDS SEED: the PCM every fixture of that
# name is made from, as a WAV in the work folder.
master() {
  local name=$1 rate=$2 bits=$3 ch=$4 dur=$5 seed=$6 graph codec
  local f1=$((440 + seed * 113)) f2=$((1499 + seed * 211))
  if [ "$ch" = 2 ]; then
    graph="sine=f=$f1:r=$rate:d=$dur[a];sine=f=$f2:r=$rate:d=$dur[b];[a][b]join=inputs=2:channel_layout=stereo,volume=4[s];
           anoisesrc=r=$rate:d=$dur:c=white:a=0.03:s=$seed[n1];anoisesrc=r=$rate:d=$dur:c=white:a=0.03:s=$((seed + 100))[n2];
           [n1][n2]join=inputs=2:channel_layout=stereo[n];[s][n]amix=inputs=2:normalize=0[out]"
  else
    graph="sine=f=$f1:r=$rate:d=$dur,volume=4[s];anoisesrc=r=$rate:d=$dur:c=white:a=0.03:s=$seed[n];[s][n]amix=inputs=2:normalize=0[out]"
  fi
  case $bits in
    8) codec=pcm_u8 ;; 16) codec=pcm_s16le ;; 24) codec=pcm_s24le ;; 32) codec=pcm_s32le ;; f32) codec=pcm_f32le ;;
  esac
  ff -filter_complex "$graph" -map '[out]' -c:a "$codec" "${bitexact[@]}" "$work/$name.wav"
}

# entry FILE MASTER CODEC LOSSLESS: one manifest line. The hash is of the
# master's samples as little-endian PCM (8-bit: signed), which is what the
# tests pack decoded samples into.
entry() {
  local file=$1 name=$2 codec=$3 lossless=$4 raw rate ch bits frames sum bytes
  read -r rate ch bits < "$work/$name.fmt"
  case $bits in
    8) raw=s8; bytes=1 ;; 16) raw=s16le; bytes=2 ;; 24) raw=s24le; bytes=3 ;; 32) raw=s32le; bytes=4 ;; f32) raw=f32le; bytes=4 ;;
  esac
  if [ ! -f "$work/$name.raw" ]; then
    ff -i "$work/$name.wav" -f "$raw" -c:a "pcm_$raw" "$work/$name.raw"
  fi
  frames=$(($(stat -c %s "$work/$name.raw") / bytes / ch))
  sum=$(sha256sum "$work/$name.raw" | cut -d' ' -f1)
  echo "$file $codec $rate $bits $ch $frames $lossless $sum" >> manifest.txt
}

mk() { # mk NAME RATE BITS CHANNELS SECONDS SEED
  master "$@"
  echo "$2 $4 $3" > "$work/$1.fmt"
}

mk a_44_16_2 44100 16 2 0.30 1
mk b_44_16_2 44100 16 2 0.25 2
mk a_48_16_1 48000 16 1 0.25 3
mk a_44_24_1 44100 24 1 0.20 4
mk a_48_24_2 48000 24 2 0.12 5
mk a_96_24_2 96000 24 2 0.22 6
mk b_96_24_2 96000 24 2 0.18 7
mk a_192_24_2 192000 24 2 0.09 8
mk a_96_16_2 96000 16 2 0.10 9
mk a_44_8_1 44100 8 1 0.10 10
mk a_48_32_2 48000 32 2 0.08 11
mk a_48_f32_2 48000 f32 2 0.08 12

# ---- FLAC ----
flac() { # flac OUT MASTER BITS [extra ffmpeg options]
  local out=$1 name=$2 bits=$3; shift 3
  local fmt=s16; [ "$bits" != 16 ] && fmt=s32
  ff -i "$work/$name.wav" -c:a flac -sample_fmt "$fmt" -bits_per_raw_sample "$bits" "$@" "${bitexact[@]}" "$out"
  entry "$out" "$name" flac 1
}
flac a_44_16_2.flac a_44_16_2 16 -frame_size 1152
flac b_44_16_2.flac b_44_16_2 16
flac a_48_16_1.flac a_48_16_1 16
flac a_44_24_1.flac a_44_24_1 24
flac a_96_24_2.flac a_96_24_2 24
flac b_96_24_2.flac b_96_24_2 24
flac a_192_24_2.flac a_192_24_2 24
flac a_96_16_2.flac a_96_16_2 16
# Fixed predictors only, small blocks, no stereo decorrelation.
flac a_44_16_2_fixed.flac a_44_16_2 16 -compression_level 1 -lpc_type none -ch_mode indep -frame_size 576
# Long predictors, Rice2 partitions and every stereo mode.
flac a_48_24_2_max.flac a_48_24_2 24 -compression_level 12 -lpc_type cholesky -frame_size 2048
flac a_48_32_2.flac a_48_32_2 32 -strict experimental
# An ID3v2 tag in front of the stream, as some taggers write it.
{ printf 'ID3\x04\x00\x00\x00\x00\x00\x0a'; printf 'junkjunk\x00\x00'; cat a_48_16_1.flac; } > a_48_16_1_id3.flac
entry a_48_16_1_id3.flac a_48_16_1 flac 1

# ---- ALAC in MP4 ----
alac() { # alac OUT MASTER BITS
  local fmt=s16p; [ "$3" != 16 ] && fmt=s32p
  ff -i "$work/$2.wav" -c:a alac -sample_fmt "$fmt" "${bitexact[@]}" "$1"
  entry "$1" "$2" alac 1
}
alac a_44_16_2.m4a a_44_16_2 16
alac b_44_16_2.m4a b_44_16_2 16
alac a_48_16_1.m4a a_48_16_1 16
alac a_44_24_1.m4a a_44_24_1 24
alac a_96_24_2.m4a a_96_24_2 24
alac a_192_24_2.m4a a_192_24_2 24
# The index at the front, as "fast start" files have it.
ff -i a_48_16_1.m4a -c copy -movflags +faststart "${bitexact[@]}" a_48_16_1_faststart.m4a
entry a_48_16_1_faststart.m4a a_48_16_1 alac 1

# ---- WAV ----
wav() { # wav OUT MASTER CODEC [extra]
  local out=$1 name=$2 codec=$3; shift 3
  ff -i "$work/$name.wav" -c:a "$codec" "$@" "$out"
  entry "$out" "$name" wav 1
}
wav a_44_16_2.wav a_44_16_2 pcm_s16le "${bitexact[@]}"
wav a_48_24_2.wav a_48_24_2 pcm_s24le "${bitexact[@]}"     # WAVE_FORMAT_EXTENSIBLE
wav a_44_8_1.wav a_44_8_1 pcm_u8 "${bitexact[@]}"
wav a_48_32_2.wav a_48_32_2 pcm_s32le "${bitexact[@]}"
wav a_48_f32_2.wav a_48_f32_2 pcm_f32le "${bitexact[@]}"
# A LIST chunk before the data and an odd-sized chunk after it.
wav a_48_16_1_list.wav a_48_16_1 pcm_s16le -metadata title="Swara fixture" -metadata artist=odd
printf 'junk\x03\x00\x00\x00abc\x00' >> a_48_16_1_list.wav

# ---- AIFF and AIFF-C ----
aiff() { # aiff OUT MASTER CODEC
  ff -i "$work/$2.wav" -c:a "$3" "${bitexact[@]}" -f aiff "$1"
  entry "$1" "$2" aiff 1
}
aiff a_44_16_2.aif a_44_16_2 pcm_s16be
aiff a_48_24_2.aif a_48_24_2 pcm_s24be
aiff a_44_8_1.aif a_44_8_1 pcm_s8
aiff a_48_32_2.aif a_48_32_2 pcm_s32be
aiff a_48_16_1_sowt.aifc a_48_16_1 pcm_s16le          # AIFF-C, little-endian
aiff a_48_f32_2.aifc a_48_f32_2 pcm_f32be             # AIFF-C, float

# ---- lossy: no reference hash, the tests compare against the WAV ----
ff -i "$work/a_44_16_2.wav" -c:a libmp3lame -b:a 128k "${bitexact[@]}" a_44_16_2_cbr.mp3
entry a_44_16_2_cbr.mp3 a_44_16_2 mp3 0
ff -i "$work/a_44_16_2.wav" -c:a libmp3lame -q:a 4 "${bitexact[@]}" a_44_16_2_vbr.mp3
entry a_44_16_2_vbr.mp3 a_44_16_2 mp3 0
ff -i "$work/a_48_16_1.wav" -c:a libmp3lame -b:a 64k "${bitexact[@]}" a_48_16_1.mp3
entry a_48_16_1.mp3 a_48_16_1 mp3 0
ff -i "$work/a_44_16_2.wav" -c:a libvorbis -q:a 5 "${bitexact[@]}" a_44_16_2.ogg
entry a_44_16_2.ogg a_44_16_2 vorbis 0
ff -i "$work/a_48_16_1.wav" -c:a libvorbis -q:a 3 "${bitexact[@]}" a_48_16_1.ogg
entry a_48_16_1.ogg a_48_16_1 vorbis 0

# ---- codecs Swara reports as unsupported ----
ff -i "$work/a_48_16_1.wav" -c:a libopus -b:a 32k "${bitexact[@]}" a_48_16_1.opus
entry a_48_16_1.opus a_48_16_1 opus 0
ff -i "$work/a_44_16_2.wav" -c:a aac -b:a 64k "${bitexact[@]}" a_44_16_2_aac.m4a
entry a_44_16_2_aac.m4a a_44_16_2 aac 0
ff -i "$work/a_44_16_2.wav" -c:a aac -b:a 64k "${bitexact[@]}" -f adts a_44_16_2.aac
entry a_44_16_2.aac a_44_16_2 aac 0

du -cb ./*.flac ./*.m4a ./*.wav ./*.aif ./*.aifc ./*.mp3 ./*.ogg ./*.opus ./*.aac | tail -1
