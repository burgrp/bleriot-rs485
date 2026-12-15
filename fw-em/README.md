# BleRiot RS485 energy-meter firmware

`fw-em` is the importable BleRiot `energymeter` firmware for one three-phase DIN-rail energy meter
connected to one Bleriot RS485 board. Each firmware image polls one local meter.
The development inventory contains `em.test`. Deployment inventories supply their
own instance names, identities, and meter configuration.

## Registry contract

The historical deployed Registry prefixes are `em.grid.*` and `em.house.*`.
Each instance exposes the same 20 read-only measurements
defined in `spec/device_type.go`, including the existing titles and units.
Wire tags remain the historical Modbus word address plus one.

Values travel over BleRiot as the meter's raw IEEE-754 float32 bits. The hub
converts them to Registry numbers and maps NaN or infinity to `nil`.

## Meter protocol

The implementation follows pages 10-13 of
`../doc/Three phase four wire din-rail energy meter.pdf`:

- Modbus RTU function `0x04` for input registers
- slave address 1, 9600 baud, 8 data bits, even parity, 1 stop bit by default
- two Modbus words per IEEE-754 float32 value
- seven contiguous reads for the 20 measurements

The manual's `43 6B 58 0E` example is high-word-first and is the default.
Set `WordOrderLowFirst` in an instance config only when a meter is verified to
use swapped 16-bit words. A register remains null until its first valid response;
after that, transient timeouts retain the last valid value. If a register has no
valid response for 15 seconds, it changes to null once; a valid response restores
it. Scheduled hub reads return the current raw value or null state.

The transport waits for a continuously quiet RS485 bus before each request and
allows a 15 ms inter-byte response gap for compatibility with this meter.

## Board wiring

The board schematic connects USART1 TX/RX to `PB6`/`PB7` and the ST3485E
direction input to `PF4`. The PAN211x uses `PF3` for CSN, `PA2` for SCK, and
`PA3` for bidirectional data. J4 is GND, B, A on pins 1, 2, 3.

The board has no RS485 isolation, termination, or fail-safe bias network. Use a
common ground and provide termination/bias appropriate to the bus topology.

The inventory selects `PY32F030x8` (64 KiB flash, 8 KiB SRAM).
This target matches the fitted `PY32F030F18Px`.

## Status LED

The WS2812B smart LED D3 uses `PF0` and the shared BleRiot WS2812 driver.
The LED uses CPG's green (`0x00FF10`) and red (`0xFF000A`) tones:

- Steady green: the BleRiot link is online and at least one meter measurement is valid.
- Red pulse, 200 ms on and 800 ms off: the BleRiot link is online, but no meter measurements are valid.
- Orange pulse, 200 ms on and 800 ms off: the BleRiot link is offline or has not received its first packet.
- Fast red flashes, 100 ms on and 100 ms off: a fatal startup error stopped the firmware.

The BleRiot link stays online for 10 seconds after a valid packet.
The meter indication stays red until the first valid measurement.
It returns to red when all measurements expire after the configured `DisconnectMs` interval (15 seconds by default).
The orange offline indication takes priority over the red meter indication.
The firmware uses full brightness and sends a new frame only when the color changes.

The ordinary LED D4 shares `PF0` with D3's data input.
The firmware cannot control these LEDs independently.
If the smart LED driver fails, the firmware logs the error through RTT and flashes D4 instead.

## Build and flash

```sh
go test ./...
go run ./cmd/dev node gen --name em.test
go run ./cmd/dev node build --name em.test --disassembly
go run ./cmd/dev node build --name em.test --flash --rtt
```

The device type owns the scheduler-tasks, 1024-byte stack, RTT, and pyOCD build
profile. BleRiot generates a private module under `.bleriot/firmware/<instance>`
and calls `energymeter.Run` with the selected node's address, key, RF channel,
and meter configuration. Start the bridge with the Registry endpoint used by the site:

```sh
go run ./cmd/dev hub --registry http://registry-host:port
```