#!/bin/zsh
# finish.sh — after rec.mjs: X-ready copy (< 10 MB), review frames, copy to ~/Downloads.
#   zsh video/finish.sh [crf]   (default CRF 22; raise it if the X copy is over 10 MB)
set -e
cd "$(dirname $0)/out"
CRF=${1:-22}
ffmpeg -v error -y -i blackout-final.mp4 -c:v libx264 -preset veryslow -crf $CRF -tune stillimage -pix_fmt yuv420p \
  -x264-params keyint=150 -c:a aac -b:a 96k -ac 2 -ar 48000 -movflags +faststart blackout-x.mp4
mkdir -p frames
for p in 16:hook 24:switch 91:evidence 120:closing; do
  ffmpeg -v error -y -ss ${p%%:*} -i blackout-final.mp4 -frames:v 1 -q:v 2 frames/${p##*:}.jpg
done
cp blackout-final.mp4 ~/Downloads/blackout-demo.mp4
for f in blackout-final.mp4 blackout-x.mp4; do
  printf "%-20s %6.1fs %5.2f MB  %s\n" $f $(ffprobe -v error -show_entries format=duration -of csv=p=0 $f) \
    $(( $(stat -f %z $f) / 1048576.0 )) "$(ffprobe -v error -select_streams v -show_entries stream=codec_name,width,height -of csv=p=0 $f)"
done
