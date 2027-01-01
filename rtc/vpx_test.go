package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"github.com/pion/rtp/codecs"
	"github.com/pion/webrtc/v4"
	"os"
	"strings"
	"testing"
	"time"
)

// Exercise the exact FrameBus downlink packetWriter over real ICE/DTLS/SRTP.
func TestVPxWebRTCLoopback(t *testing.T) {
	for _, codec := range []string{"vp8", "vp9"} {
		t.Run(codec, func(t *testing.T) {
			mux := testGateway(t)
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			sender, err := peer(false, mux)
			if err != nil {
				t.Fatal(err)
			}
			defer sender.Close()
			receiver, err := peer(true, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer receiver.Close()
			capability := webrtc.RTPCodecCapability{MimeType: "video/" + strings.ToUpper(codec), ClockRate: 90000}
			if codec == "vp9" {
				capability.SDPFmtpLine = "profile-id=0"
			}
			track, err := webrtc.NewTrackLocalStaticRTP(capability, "video", "codec-test")
			if err != nil {
				t.Fatal(err)
			}
			if _, err = sender.AddTrack(track); err != nil {
				t.Fatal(err)
			}
			if _, err = receiver.AddTransceiverFromKind(webrtc.RTPCodecTypeVideo, webrtc.RTPTransceiverInit{Direction: webrtc.RTPTransceiverDirectionRecvonly}); err != nil {
				t.Fatal(err)
			}
			got := make(chan []byte, 16)
			receiver.OnTrack(func(remote *webrtc.TrackRemote, _ *webrtc.RTPReceiver) {
				var data []byte
				var vp8 codecs.VP8Packet
				var vp9 codecs.VP9Packet
				for {
					p, _, err := remote.ReadRTP()
					if err != nil {
						return
					}
					var unit []byte
					if codec == "vp8" {
						unit, err = vp8.Unmarshal(p.Payload)
					} else {
						unit, err = vp9.Unmarshal(p.Payload)
					}
					if err != nil {
						return
					}
					data = append(data, unit...)
					if p.Marker {
						got <- data
						data = nil
					}
				}
			})
			offer, err := description(ctx, receiver, true)
			if err != nil {
				t.Fatal(err)
			}
			if err = sender.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeOffer, SDP: offer}); err != nil {
				t.Fatal(err)
			}
			answer, err := description(ctx, sender, false)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(answer, strings.ToUpper(codec)+"/90000") {
				t.Fatal("codec absent in SDP")
			}
			if err = receiver.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: answer}); err != nil {
				t.Fatal(err)
			}
			for sender.ConnectionState() != webrtc.PeerConnectionStateConnected {
				select {
				case <-ctx.Done():
					t.Fatal(ctx.Err())
				case <-time.After(10 * time.Millisecond):
				}
			}
			body, err := os.ReadFile("../server/internal/vpx/testdata/" + codec + ".ivf")
			if err != nil {
				t.Fatal(err)
			}
			writer := packetWriter{codec: codec}
			count := 0
			for body = body[32:]; len(body) > 0; {
				n := int(binary.LittleEndian.Uint32(body))
				data := body[12 : 12+n]
				if err = writer.write(track, &frame{Data: data, Timestamp: uint32(count * 3000)}, 0); err != nil {
					t.Fatal(err)
				}
				select {
				case actual := <-got:
					if !bytes.Equal(actual, data) {
						t.Fatal("RTP altered encoded frame")
					}
				case <-ctx.Done():
					t.Fatal(ctx.Err())
				}
				count++
				body = body[12+n:]
			}
			if count != 12 {
				t.Fatal(count)
			}
		})
	}
}
