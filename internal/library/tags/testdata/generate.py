"""Rewrites copies of the ffmpeg fixtures with Mutagen. Called by generate.sh."""
import base64
import shutil
import sys

from mutagen.aiff import AIFF
from mutagen.flac import FLAC, Picture
from mutagen.id3 import APIC, ID3, TCMP, TCON, TDRC, TIT2, TPE1, TXXX, delete
from mutagen.mp4 import MP4
from mutagen.oggopus import OggOpus
from mutagen.oggvorbis import OggVorbis
from mutagen.wave import WAVE

jpg = open(sys.argv[1], "rb").read()
ARTISTS = ["Alpha", "Beta/Gamma"]
TITLE = "Sång Ünïcode 日本"


def copy(src, dst):
    shutil.copy(src, dst)
    return dst


f = FLAC(copy("ffmpeg.flac", "mutagen.flac"))
f["artist"] = ARTISTS
f["albumartist"] = ["Various Artists"]
f["compilation"] = ["1"]
f["tracknumber"] = ["3"]
f["tracktotal"] = ["12"]
f["discnumber"] = ["2"]
f["date"] = ["2001-08-27"]
f["genre"] = ["Electronic", "Pop"]
f.save()

# ID3: UTF-8 2.4, UTF-16 2.3 (Mutagen joins the values with "/" there, as the
# 2.3 specification says), UTF-16 2.4 with a byte order mark per value.
for version, name, enc in ((4, "mutagen-v24.mp3", 3), (3, "mutagen-v23.mp3", 1), (4, "mutagen-v24-utf16.mp3", 1)):
    path = copy("ffmpeg-v24.mp3", name)
    t = ID3(path)
    for frame in ("TPE1", "TIT2", "TDRC", "TCON"):
        t.delall(frame)
    t.add(TPE1(encoding=enc, text=ARTISTS))
    t.add(TIT2(encoding=enc, text=[TITLE]))
    t.add(TCMP(encoding=enc, text=["1"]))
    t.add(TDRC(encoding=enc, text=["2001-08-27"]))
    t.add(TCON(encoding=enc, text=["17", "Pop"] if version == 4 else ["Rock", "Pop"]))
    t.add(TXXX(encoding=enc, desc="MusicBrainz Album Id", text=["11111111-2222-3333-4444-555555555555"]))
    t.save(path, v2_version=version)

# ID3v1 only: 30 bytes of Latin-1 per field at the end of the file.
path = copy("ffmpeg-v24.mp3", "mutagen-v1.mp3")
ID3(path).save(path, v1=2)
delete(path, delete_v1=False, delete_v2=True)

m = MP4(copy("ffmpeg-aac.m4a", "mutagen.m4a"))
m["\xa9ART"] = ARTISTS
m["aART"] = ["Various Artists"]
m["cpil"] = True
m["trkn"] = [(3, 12)]
m["disk"] = [(2, 2)]
m["\xa9day"] = ["2001-08-27T07:00:00Z"]
m.save()

pic = Picture()
pic.type = 3
pic.mime = "image/jpeg"
pic.width = pic.height = 16
pic.depth = 24
pic.data = jpg
for cls, src, dst in ((OggVorbis, "ffmpeg.ogg", "mutagen.ogg"), (OggOpus, "ffmpeg.opus", "mutagen.opus")):
    o = cls(copy(src, dst))
    o["artist"] = ARTISTS
    o["albumartist"] = ["Various Artists"]
    o["metadata_block_picture"] = [base64.b64encode(pic.write()).decode("ascii")]
    o.save()

a = AIFF(copy("ffmpeg.aiff", "mutagen.aiff"))
a.tags.delall("TPE1")
a.tags.add(TPE1(encoding=3, text=ARTISTS))
a.tags.add(APIC(encoding=3, mime="image/jpeg", type=3, desc="front", data=jpg))
a.save()

w = WAVE(copy("ffmpeg.wav", "mutagen.wav"))
if w.tags is None:
    w.add_tags()
w.tags.add(TPE1(encoding=3, text=ARTISTS))
w.tags.add(TIT2(encoding=3, text=[TITLE]))
w.tags.add(APIC(encoding=3, mime="image/jpeg", type=3, desc="", data=jpg))
w.save()
