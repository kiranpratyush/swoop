package voice

import "testing"

func TestParseMics(t *testing.T) {
	ms := parseMics(`Source #1
	State: SUSPENDED
	Name: alsa_output.pci.HiFi__Speaker__sink.monitor
	Description: Monitor of Speaker
Source #2
	Name: alsa_input.pci-0000.HiFi__Mic1__source
	Description: Digital Microphone
Source #3
	Name: alsa_input.usb-Depstech_webcam.analog-stereo
	Description: Depstech webcam Analog Stereo
`)
	if len(ms) != 2 || ms[0].Label != "Depstech webcam Analog Stereo" || ms[1].Label != "Digital Microphone" {
		t.Fatalf("%+v", ms)
	}
	if m, err := Find(ms, "WEBCAM"); err != nil || m != ms[0] {
		t.Errorf("Find: %v %v", m, err)
	}
	if _, err := Find(ms, "nope"); err == nil {
		t.Error("Find should fail")
	}
}
