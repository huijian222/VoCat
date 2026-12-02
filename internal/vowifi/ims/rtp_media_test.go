package ims

import (
	"context"
	"errors"
	"math"
	"net"
	"strings"
	"testing"
	"time"
)

func TestRTPMediaCarriesPCMOverPCMA(t *testing.T) {
	left, err := newRTPMedia(net.IPv4(127, 0, 0, 1))
	if err != nil {
		t.Fatal(err)
	}
	defer left.Close()
	right, err := newRTPMedia(net.IPv4(127, 0, 0, 1))
	if err != nil {
		t.Fatal(err)
	}
	defer right.Close()
	if err := left.configureRemote(right.offerSDP(net.IPv4(127, 0, 0, 1))); err != nil {
		t.Fatal(err)
	}
	if err := right.configureRemote(left.answerSDP(net.IPv4(127, 0, 0, 1))); err != nil {
		t.Fatal(err)
	}
	want := make([]int16, rtpPacketSamples)
	for index := range want {
		want[index] = int16(9000 * math.Sin(float64(index)*2*math.Pi/40))
	}
	if err := left.WritePCM(want); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	got, err := right.ReadPCM(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != len(want) {
		t.Fatalf("received %d samples, want %d", len(got), len(want))
	}
	for index := range got {
		if difference := math.Abs(float64(got[index]) - float64(want[index])); difference > 700 {
			t.Fatalf("sample %d difference %.0f exceeds G.711 tolerance", index, difference)
		}
	}
}

func TestParseAudioSDPRejectsMissingEndpoint(t *testing.T) {
	if _, _, _, _, err := parseAudioSDP([]byte("v=0\r\nm=audio 0 RTP/AVP 8\r\n")); err == nil {
		t.Fatal("expected unusable SDP error")
	}
}

func carrierAudioSDP(formats string, rtpmaps ...string) []byte {
	lines := []string{
		"v=0",
		"o=- 1 1 IN IP4 127.0.0.1",
		"s=-",
		"c=IN IP4 127.0.0.1",
		"t=0 0",
		"m=audio 40000 RTP/AVP " + formats,
	}
	lines = append(lines, rtpmaps...)
	lines = append(lines, "a=sendrecv", "")
	return []byte(strings.Join(lines, "\r\n"))
}

func TestConfigureRemotePrefersTranscodableCodecOverRemoteOrder(t *testing.T) {
	media, err := newRTPMedia(net.IPv4(127, 0, 0, 1))
	if err != nil {
		t.Fatal(err)
	}
	defer media.Close()
	// Carriers usually rank AMR-WB/AMR first; G.711 must still be chosen.
	offer := carrierAudioSDP("104 102 8 0 100",
		"a=rtpmap:104 AMR-WB/16000",
		"a=rtpmap:102 AMR/8000",
		"a=rtpmap:8 PCMA/8000",
		"a=rtpmap:0 PCMU/8000",
		"a=rtpmap:100 telephone-event/8000",
	)
	if err := media.configureRemote(offer); err != nil {
		t.Fatal(err)
	}
	codec, offered := media.negotiation()
	if codec != "PCMA" || media.payloadType != 8 || !media.audioSupported() {
		t.Fatalf("codec = %q payload = %d supported = %v, want PCMA/8", codec, media.payloadType, media.audioSupported())
	}
	if strings.Join(offered, ",") != "AMR-WB,AMR,PCMA,PCMU" {
		t.Fatalf("offered = %v", offered)
	}
	answer := string(media.answerSDP(net.IPv4(127, 0, 0, 1)))
	if !strings.Contains(answer, " RTP/AVP 8\r\n") || !strings.Contains(answer, "a=rtpmap:8 PCMA/8000") {
		t.Fatalf("answer SDP did not select PCMA:\n%s", answer)
	}
}

func TestConfigureRemoteRecognizesStaticPCMUWithoutRTPMap(t *testing.T) {
	media, err := newRTPMedia(net.IPv4(127, 0, 0, 1))
	if err != nil {
		t.Fatal(err)
	}
	defer media.Close()
	if err := media.configureRemote(carrierAudioSDP("104 0", "a=rtpmap:104 AMR-WB/16000")); err != nil {
		t.Fatal(err)
	}
	if codec := media.Codec(); codec != "PCMU" || media.payloadType != 0 || !media.audioSupported() {
		t.Fatalf("codec = %q payload = %d, want PCMU/0", codec, media.payloadType)
	}
}

func TestAMROnlyOfferStillConnectsButRefusesAudioBridging(t *testing.T) {
	media, err := newRTPMedia(net.IPv4(127, 0, 0, 1))
	if err != nil {
		t.Fatal(err)
	}
	defer media.Close()
	offer := carrierAudioSDP("104 102 100",
		"a=rtpmap:104 AMR-WB/16000",
		"a=rtpmap:102 AMR/8000",
		"a=rtpmap:100 telephone-event/8000",
	)
	if err := media.configureRemote(offer); err != nil {
		t.Fatalf("AMR-only offer must still be accepted for signalling: %v", err)
	}
	if !media.ready() || media.audioSupported() || media.Codec() != "AMR-WB" {
		t.Fatalf("ready = %v supported = %v codec = %q", media.ready(), media.audioSupported(), media.Codec())
	}
	// The answer keeps the remote's codec so the call can still be answered.
	if answer := string(media.answerSDP(net.IPv4(127, 0, 0, 1))); !strings.Contains(answer, "a=rtpmap:104 AMR-WB/16000") {
		t.Fatalf("answer SDP changed the AMR-only answer:\n%s", answer)
	}
	if err := media.WritePCM(make([]int16, rtpPacketSamples)); !errors.Is(err, ErrCallCodecUnsupported) {
		t.Fatalf("WritePCM error = %v, want ErrCallCodecUnsupported", err)
	}
}
