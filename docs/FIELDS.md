# Field reference

What each field in an entity's `data` means, how to measure it on the
machine, and which values it takes. Look a field up here before you add
it to an entity; add a row here in the same change when you add a new one.

## Rules for every field

- **Missing means unknown.** Leave a field out until you have measured it.
  Never fill it in from a datasheet of a similar machine.
- **`false` is a measurement.** A capability set to `false` says the machine
  lacks it, and its evidence must report `not-exposed`
  ([VERIFY.md](VERIFY.md#the-results-hardware-validated-needs)).
- **Measured on the real unit**, with the command or file named below.
  The entity's `sources` say where each value came from.
- **Facts never trigger behaviour.** A consumer acts only on a policy or
  quirk the model references (CONTRIBUTING, "Policy is not hardware fact").
  A field listed as read below is read for information or to fill a value
  the model's own policy asks for.
- **Closed sets are checked.** Fields marked *closed* take only the values
  listed; `oddc validate` refuses anything else. A new value is added here
  and in `pkg/oddc/fields.go` in the same change.

## Kinds

An entity's kind decides its directory under `catalog/entities/` and where a
model places it.

| Kind | Directory | Placed at |
|---|---|---|
| AudioCodecComponent | `audio/` | `hardware.audio.codec` |
| AudioControllerComponent | `audio/` | `hardware.audio.controller` |
| BluetoothComponent | `bluetooth/` | `hardware.network.bluetooth.primary` |
| CameraComponent | `camera/` | `hardware.camera.front`, `.rear` |
| CardReaderComponent | `cardreader/` | `hardware.storage.cardReader.primary` |
| DisplayComponent | `display/` | `hardware.display.internal.primary` |
| EthernetComponent | `ethernet/` | `hardware.network.ethernet.primary` |
| FingerprintComponent | `fingerprint/` | `hardware.security.fingerprint.primary` |
| GraphicsComponent | `graphics/` | `hardware.graphics.integrated`, `.discrete` |
| KeyboardComponent | `keyboard/` | `hardware.input.keyboard.primary` |
| PenComponent | `pen/` | `hardware.input.pen.primary` |
| ProcessorComponent | `processor/` | `hardware.processor.primary` |
| QuickKeysComponent | `quickkeys/` | `hardware.input.quickKeys.primary` |
| SensorHubComponent | `sensorhub/` | `hardware.sensors.hub` |
| SmartCardReaderComponent | `smartcardreader/` | `hardware.security.smartCardReader.primary` |
| ThunderboltComponent | `thunderbolt/` | `hardware.usbC.thunderbolt` |
| TouchpadComponent | `touchpad/` | `hardware.input.touchpad.primary` |
| TouchscreenComponent | `touchscreen/` | `hardware.input.touchscreen.primary` |
| UsbControllerComponent | `usbcontroller/` | `hardware.usb.controller` |
| WifiComponent | `wifi/` | `hardware.network.wifi.primary` |
| WwanComponent | `wwan/` | `hardware.network.wwan.primary` |
| Security | `security/` | `security.<name>` ([SECURITY.md](SECURITY.md)) |

DeviceClass (`class/`), DeviceFamily (`family/`), DeviceModel (`model/`),
Quirk (`quirk/`) and Vendor (`vendor/`) are not placed; models refer to
them by `ref`.

A new kind gets a row here in the same pull request as its first entity.
Its directory is the kind without `Component`, in lower case; its place is
the nearest existing `hardware.<area>` group. A second part of the same
kind in one model takes a name of its own (`secondary`, `front`), never a
list.

## Model capabilities

Fields under `capabilities` on a DeviceModel. Each one is also a result
of that name in the model's evidence.

| Field | Means | Measure | Values | Read by |
|---|---|---|---|---|
| `capabilities.embeddedController` | protocol of the embedded controller | `cros_ec`: `/sys/class/chromeos/cros_ec` exists; `acpi`: only the ACPI EC (`PNP0C09`) is present | *closed:* `cros_ec`, `acpi` | nothing yet |
| `capabilities.amdPstate` | the AMD P-State driver runs | `/sys/devices/system/cpu/amd_pstate/status` | `true`, `false` | nothing yet |
| `capabilities.chargeThresholds` | the firmware takes charge thresholds | `charge_control_start_threshold` and `charge_control_end_threshold` under `/sys/class/power_supply/BAT*`; a write must change charging | `true`, `false` | gjallarOS battery module, with the class's `policy.power.chargeThresholds` |
| `capabilities.platformProfiles` | ACPI platform profiles exist | `/sys/firmware/acpi/platform_profile_choices` | `true`, `false` | nothing yet |
| `capabilities.usb4` | the host router speaks USB4 | `/sys/bus/thunderbolt/devices/0-0/generation` is 4 | `true`, `false` | nothing yet |
| `capabilities.tabletModeSwitch` | a switch reports tablet mode | `SW_TABLET_MODE` from an input device on folding the screen | `true`, `false` | `capabilities/tablet-mode.nix` ([WORKFLOW.md](WORKFLOW.md)) |
| `capabilities.kickstandSwitch` | a kickstand reports tablet mode | `acpiId` of the switch device, `switch` event and `closedValue` read with the stand closed | object | `capabilities/tablet-mode.nix` |

## Component fields

Every component:

| Field | Means | Values |
|---|---|---|
| `vendor` | maker of the part | `{ "name": … }` |
| `model` | the part's own model name | `{ "name": … }` |
| `deviceId` | ID the bus reports, `vendor:device` in hex, lower case | `03f0:0a56`; for displays the EDID manufacturer and product, `lgd:05a4` |
| `bus` | bus the part sits on, as Linux enumerates it | *closed:* `pci`, `usb`, `hid`, `i2c`, `edid` |
| `driver` | kernel driver bound to it on the real machine | must be among the drivers in the model's evidence ([VERIFY.md](VERIFY.md)) |
| `usbIdentity` | whether the part has a per-unit serial | CONTRIBUTING, "USB identity of a part" |
| `support` | Linux support and planned work | [WORKFLOW.md](WORKFLOW.md), CONTRIBUTING "Planned work and tips" |

`bus` says where ODDC reads the part's ID: `pci` and `usb` from
`/sys/bus/pci` and `/sys/bus/usb`, `hid` from `/sys/bus/hid` (a USB
keyboard or button pad matched as HID), `i2c` for an HID-over-I2C input
device such as a touchpad (the facts list it under `hid`), `edid` from the
panel's EDID.

By kind:

| Kind | Field | Means | Values |
|---|---|---|---|
| Display | `selfRefresh` | panel self refresh the panel supports | *closed:* `psr1`, `psr2`, `none`. i915: `Sink support` in debugfs `i915_psr_status` of the eDP connector; amdgpu: `psr_capability` |
| Display | `interface`, `refreshHz`, `resolution`, `size` | link, rate, pixels, millimetres from the EDID | as read |
| Graphics | `capabilities.compute` | the GPU runs compute jobs | `true`, `false`; the runtime used goes in the evidence, not here |
| Touchscreen, Pen | `capabilities`, `classification`, `technology` | contacts, pressure levels, tilt, eraser; what the part is (`pen`, `touchscreen`); sensor technology (`emr`) | from a guided test on the machine; libwacom data as a source |
| Thunderbolt | `presence` | when the controller is on the bus | text |
| Camera | `streams` | each video stream (`color`, `infrared`) by its V4L2 name, with format, size, rate and emitter where measured | from the V4L2 node and captured frames |
| QuickKeys, Keyboard | `protocol`, `functions`, `controls`, `access` | report layout the `oddc` tools read | CONTRIBUTING, "Which module reads what" |

## Placement

How a model places a component (`attachment`, `usbPort`, `connectType`,
`detachSignal`) is in [CONTRACT.md](CONTRACT.md).
