//go:build tinygo

package energymeter

import (
	"image/color"
	"machine"
	"runtime"
	"time"

	"github.com/burgrp/bleriot-rs485/fw-em/spec"
	"github.com/burgrp/bleriot/lib/node"
	"github.com/burgrp/bleriot/lib/node/pan211x"
	"github.com/burgrp/tinygo-drivers/ws2812"
)

const (
	pinRadioCSN  = machine.PF3
	pinRadioSCK  = machine.PA2
	pinRadioData = machine.PA3
	pinStatus    = machine.PF0

	defaultPollMs       = 5000
	defaultDisconnectMs = 15000
	readRetries         = 3
)

type firmwareConfigError string

func (err firmwareConfigError) Error() string { return string(err) }

const (
	errMeterAddress firmwareConfigError = "meter address must be between 1 and 247"
	errBaud         firmwareConfigError = "meter baud must be 1200, 2400, 4800, or 9600"
	errParity       firmwareConfigError = "invalid meter parity"
	errWordOrder    firmwareConfigError = "invalid meter word order"
)

type meterPoller struct {
	client     *modbusClient
	device     *Device
	config     spec.Config
	freshness  [len(measurementTags)]measurementFreshness
	disconnect int64
}

func (poller *meterPoller) run() {
	for {
		started := monotonicNanos()
		for _, run := range spec.PollRuns {
			poller.pollRun(run)
			runtime.Gosched()
		}
		poller.expireMeasurements(monotonicNanos())
		remaining := int64(time.Duration(poller.config.PollMs)*time.Millisecond) - (monotonicNanos() - started)
		if remaining > 0 {
			time.Sleep(time.Duration(remaining))
		}
	}
}

func (poller *meterPoller) pollRun(run spec.Run) {
	var values []int32
	var err error
	for attempt := uint8(0); attempt < readRetries; attempt++ {
		values, err = poller.client.readFloat32s(poller.config.MeterAddress, run.Base, run.Count, poller.config.WordOrder)
		if err == nil {
			break
		}
	}
	if err != nil {
		return
	}

	now := monotonicNanos()
	for offset := uint8(0); offset < run.Count; offset++ {
		index := run.First + offset
		if !finiteFloat32Bits(values[offset]) {
			continue
		}
		poller.freshness[index].record(now)
		poller.device.update(index, values[offset], true)
	}
}

func (poller *meterPoller) expireMeasurements(now int64) {
	for index := range poller.freshness {
		if poller.freshness[index].expire(now, poller.disconnect) {
			poller.device.update(uint8(index), 0, false)
		}
	}
}

func finiteFloat32Bits(raw int32) bool {
	return uint32(raw)&0x7F800000 != 0x7F800000
}

type statusLED struct {
	driver      ws2812.Device
	colors      [1]color.RGBA
	rgb         int32
	initialized bool
}

func (led *statusLED) write(rgb int32) error {
	if led.initialized && led.rgb == rgb {
		return nil
	}
	led.colors[0] = color.RGBA{
		R: byte(rgb >> 16),
		G: byte(rgb >> 8),
		B: byte(rgb),
		A: 255,
	}
	if err := led.driver.WriteColors(led.colors[:]); err != nil {
		return err
	}
	// Keep DIN low long enough to latch the color before another frame.
	time.Sleep(300 * time.Microsecond)
	led.rgb = rgb
	led.initialized = true
	return nil
}

func (led *statusLED) haltBlink(period time.Duration) {
	for {
		for _, rgb := range [...]int32{statusLEDErrorRGB, 0} {
			if err := led.write(rgb); err != nil {
				println("failed to update status LED:", err.Error())
				haltBlink(period)
			}
			time.Sleep(period)
		}
	}
}

// Run starts the RS485 energy-meter firmware with baked provisioning and configuration.
func Run(provisioning node.Provisioning, config spec.Config) {
	device := &Device{}
	pinStatus.Configure(machine.PinConfig{Mode: machine.PinInputPulldown})
	pinStatus.Low()
	pinStatus.Configure(machine.PinConfig{Mode: machine.PinOutput})
	time.Sleep(300 * time.Microsecond)
	led := statusLED{driver: ws2812.NewWS2812(pinStatus)}
	if err := led.write(device.statusLEDColor(false, true)); err != nil {
		println("failed to start status LED:", err.Error())
		haltBlink(100 * time.Millisecond)
	}

	config, err := normalizedConfig(config)
	if err != nil {
		println(err.Error())
		led.haltBlink(100 * time.Millisecond)
	}
	transport, err := newRS485Transport(config)
	if err != nil {
		println(err.Error())
		led.haltBlink(100 * time.Millisecond)
	}

	n, err := pan211x.StartNode(provisioning, pinRadioSCK, pinRadioData, pinRadioCSN, device)
	if err != nil {
		println("failed to start BleRiot node:", err.Error())
		led.haltBlink(100 * time.Millisecond)
	}

	println("Bleriot RS485 energy meter starting")
	println("meter", config.MeterAddress, "baud", config.Baud, "poll ms", config.PollMs)
	go (&meterPoller{
		client:     newModbusClient(transport),
		device:     device,
		config:     config,
		disconnect: int64(time.Duration(config.DisconnectMs) * time.Millisecond),
	}).run()
	for {
		online, pulse, _ := n.PollWithStatus()
		if err := led.write(device.statusLEDColor(online, pulse)); err != nil {
			println("failed to update status LED:", err.Error())
			haltBlink(100 * time.Millisecond)
		}
		runtime.Gosched()
	}
}

func normalizedConfig(config spec.Config) (spec.Config, error) {
	if config.MeterAddress == 0 {
		config.MeterAddress = 1
	}
	if config.MeterAddress > 247 {
		return config, errMeterAddress
	}
	if config.Baud == 0 {
		config.Baud = 9600
	}
	switch config.Baud {
	case 1200, 2400, 4800, 9600:
	default:
		return config, errBaud
	}
	if config.Parity > spec.ParityNone {
		return config, errParity
	}
	if config.WordOrder > spec.WordOrderLowFirst {
		return config, errWordOrder
	}
	if config.PollMs == 0 {
		config.PollMs = defaultPollMs
	}
	if config.DisconnectMs == 0 {
		config.DisconnectMs = defaultDisconnectMs
	}
	return config, nil
}

func haltBlink(period time.Duration) {
	for {
		pinStatus.High()
		time.Sleep(period)
		pinStatus.Low()
		time.Sleep(period)
	}
}
