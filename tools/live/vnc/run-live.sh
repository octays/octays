#!/bin/bash
cd /tmp
chmod +x /tmp/rfb.test
echo "=== :2 no security"
OCTAYS_VNC_ADDR=127.0.0.1:5902 OCTAYS_VNC_DISPLAY=:2 OCTAYS_VNC_XEVLOG=/tmp/octays-vnc/xev2.log OCTAYS_VNC_RESIZE=1 /tmp/rfb.test -test.run Live -test.v -test.timeout 90s 2>&1 
echo "=== :3 VNC authentication"
OCTAYS_VNC_ADDR=127.0.0.1:5903 OCTAYS_VNC_DISPLAY=:3 OCTAYS_VNC_PASSWORD=octays-pw /tmp/rfb.test -test.run Live -test.v -test.timeout 90s 2>&1 
