package m68kemu

import "testing"

// resetCounter counts the calls of Reset.
type resetCounter struct{ resets int }

func (d *resetCounter) Read(Size, uint32) (uint32, error) { return 0, nil }
func (d *resetCounter) Write(Size, uint32, uint32) error  { return nil }
func (d *resetCounter) Reset()                            { d.resets++ }
func (d *resetCounter) AddressRange() (start, end uint32) { return 0xf00000, 0xf000ff }

// pulseCounter also counts the calls of ResetInstruction.
type pulseCounter struct {
	resetCounter
	pulses int
}

func (d *pulseCounter) ResetInstruction() { d.pulses++ }

func TestResetInstructionDevice(t *testing.T) {
	cpu, ram := newEnvironment(t)
	plain, pulsed, mapped := &resetCounter{}, &pulseCounter{}, &pulseCounter{}
	cpu.bus.AddDevice(MapDevice(0xf00000, 0xf000ff, plain))
	cpu.bus.AddDevice(MapDevice(0xf00100, 0xf001ff, pulsed))
	cpu.bus.AddDevice(MapDevice(0xf00200, 0xf002ff, mapped))
	if err := ram.Write(Word, cpu.regs.PC, 0x4e70); err != nil { // RESET
		t.Fatal(err)
	}
	step(t, cpu)
	if plain.resets != 1 {
		t.Errorf("RESET called Reset of a plain device %d times, want 1", plain.resets)
	}
	for name, d := range map[string]*pulseCounter{"device": pulsed, "mapped device": mapped} {
		if d.pulses != 1 || d.resets != 0 {
			t.Errorf("RESET on a ResetInstructionDevice (%s): %d ResetInstruction, %d Reset calls, want 1 and 0",
				name, d.pulses, d.resets)
		}
	}

	cpu.bus.Reset()
	if plain.resets != 2 || pulsed.resets != 1 || mapped.resets != 1 || pulsed.pulses != 1 {
		t.Errorf("Bus.Reset: plain %d, pulsed %d/%d, mapped %d resets; want Reset on every device",
			plain.resets, pulsed.resets, pulsed.pulses, mapped.resets)
	}
}
