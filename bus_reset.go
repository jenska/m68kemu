package m68kemu

// ResetInstructionDevice is implemented by a device that the reset pulse of
// the RESET instruction affects differently from Bus.Reset, which is a cold
// start. The RESET instruction calls ResetInstruction in place of Reset on
// such a device: one that is not wired to the reset line implements it as a
// no-op, one that keeps part of its state resets only the rest. Bus.Reset
// calls Reset on every device, including these. A battery-backed real-time
// clock, for example, keeps its time through the RESET instruction.
type ResetInstructionDevice interface {
	ResetInstruction()
}

// resetInstruction is the reset pulse of the RESET instruction on the
// devices: ResetInstruction on a ResetInstructionDevice, Reset on the
// others.
func (b *Bus) resetInstruction() {
	for _, dev := range b.devices {
		if d, ok := unwrapDevice(dev).(ResetInstructionDevice); ok {
			d.ResetInstruction()
		} else {
			dev.Reset()
		}
	}
}
