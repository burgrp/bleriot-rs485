package energymeter

import "testing"

func TestDeviceReadTracksUpdates(t *testing.T) {
	device := &Device{}
	const index = uint8(0)
	tag := measurementTags[index]

	if _, null := device.Read(tag); !null {
		t.Fatal("new register is not null")
	}

	device.update(index, 123, true)
	if value, null := device.Read(tag); value != 123 || null {
		t.Fatalf("initial update = (%d, %t), want (123, false)", value, null)
	}

	device.update(index, 124, true)
	if value, null := device.Read(tag); value != 124 || null {
		t.Fatalf("changed update = (%d, %t), want (124, false)", value, null)
	}
	device.update(index, 0, false)
	if _, null := device.Read(tag); !null {
		t.Fatal("invalidated register is not null")
	}

	device.update(index, 124, true)
	if value, null := device.Read(tag); value != 124 || null {
		t.Fatalf("recovered update = (%d, %t), want (124, false)", value, null)
	}
}

func TestMeasurementFreshnessExpiresOnce(t *testing.T) {
	const timeout = int64(15_000)
	var freshness measurementFreshness

	if freshness.expire(timeout, timeout) {
		t.Fatal("measurement expired before its first value")
	}
	freshness.record(100)
	if freshness.expire(100+timeout-1, timeout) {
		t.Fatal("measurement expired before timeout")
	}
	if !freshness.expire(100+timeout, timeout) {
		t.Fatal("measurement did not expire at timeout")
	}
	if freshness.expire(100+timeout+1, timeout) {
		t.Fatal("measurement expired more than once")
	}

	freshness.record(200 + timeout)
	if !freshness.expire(200+2*timeout, timeout) {
		t.Fatal("recovered measurement did not expire again")
	}
}

func TestStatusLEDColor(t *testing.T) {
	tests := []struct {
		name           string
		online         bool
		pulse          bool
		meterConnected bool
		want           int32
	}{
		{name: "offline pulse", pulse: true, want: 0xFF3000},
		{name: "offline dark", want: 0},
		{name: "offline with meter pulse", pulse: true, meterConnected: true, want: 0xFF3000},
		{name: "offline with meter dark", meterConnected: true, want: 0},
		{name: "meter disconnected pulse", online: true, pulse: true, want: 0xFF000A},
		{name: "meter disconnected dark", online: true, want: 0},
		{name: "working pulse", online: true, pulse: true, meterConnected: true, want: 0x00FF10},
		{name: "working steady", online: true, meterConnected: true, want: 0x00FF10},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			device := &Device{}
			if test.meterConnected {
				device.update(0, 123, true)
			}
			if got := device.statusLEDColor(test.online, test.pulse); got != test.want {
				t.Fatalf("statusLEDColor = %#06x, want %#06x", got, test.want)
			}
		})
	}
}

func TestStatusLEDMeterExpiryAndRecovery(t *testing.T) {
	const timeout = int64(15_000)
	device := &Device{}
	var freshness [2]measurementFreshness

	for index := range freshness {
		freshness[index].record(int64(index) * 100)
		device.update(uint8(index), 123, true)
	}

	for _, test := range []struct {
		name string
		now  int64
		want int32
	}{
		{name: "before timeout", now: timeout - 1, want: 0x00FF10},
		{name: "one measurement expired", now: timeout, want: 0x00FF10},
		{name: "all measurements expired", now: timeout + 100, want: 0xFF000A},
	} {
		t.Run(test.name, func(t *testing.T) {
			for index := range freshness {
				if freshness[index].expire(test.now, timeout) {
					device.update(uint8(index), 0, false)
				}
			}
			if got := device.statusLEDColor(true, true); got != test.want {
				t.Fatalf("statusLEDColor = %#06x, want %#06x", got, test.want)
			}
		})
	}

	device.update(0, 124, true)
	if got := device.statusLEDColor(true, false); got != 0x00FF10 {
		t.Fatalf("recovered statusLEDColor = %#06x, want green", got)
	}
}
