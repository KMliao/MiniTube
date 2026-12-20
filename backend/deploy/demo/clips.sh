#!/bin/sh
set -eu
render() {
  if [ ! -s "/tmp/$1.mp4" ]; then
    ffmpeg -loglevel error -y -f lavfi -i "$2" -t 6 -threads 2 -c:v libx264 -preset veryfast -pix_fmt yuv420p "/tmp/$1.tmp.mp4"
    mv "/tmp/$1.tmp.mp4" "/tmp/$1.mp4"
  fi
}
render 1 'gradients=s=480x720:r=24:c0=0x10073a:c1=0xcc4cfe:c2=0x12eccc:n=3:type=spiral:speed=0.08'
render 2 'mandelbrot=s=480x720:r=24:end_scale=0.01:end_pts=144'
render 3 'gradients=s=480x720:r=24:c0=0x190643:c1=0xff3560:c2=0xffcc53:n=3:type=radial:speed=0.07'
render 4 'sierpinski=s=480x720:r=24'
render 5 'gradients=s=480x720:r=24:c0=0x00143c:c1=0x0ddbb0:c2=0x4066ff:n=3:type=circular:speed=0.05'
render 6 'mandelbrot=s=480x720:r=24:start_x=-0.16:start_y=1.04:start_scale=0.36:end_scale=0.02:end_pts=144,hue=h=140'
