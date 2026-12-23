package m68kemu

import (
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/jenska/m68kdasm"
)

// DisassemblyLine captures one decoded instruction plus the backing bytes.
type DisassemblyLine struct {
	Address  uint32
	Bytes    []byte
	Assembly string
}

// MemoryRange describes a region of memory to disassemble for debug output.
type MemoryRange struct {
	Start  uint32
	Length uint32
	Label  string
}

// VerboseLoggerOptions controls how much detail a VerboseLogger emits.
type VerboseLoggerOptions struct {
	IncludeRegisters bool
	IncludeCycles    bool
	MemoryRanges     []MemoryRange
}

// VerboseLogger formats trace callbacks with disassembly and optional state dumps.
type VerboseLogger struct {
	cpu     *CPU
	bus     AddressBus
	writer  io.Writer
	options VerboseLoggerOptions
}

// String renders a disassembly line with its bytes for human-readable logs.
func (line DisassemblyLine) String() string {
	byteText := formatDisassemblyBytes(line.Bytes)
	if byteText == "" {
		return fmt.Sprintf("%08x: %s", line.Address, line.Assembly)
	}
	return fmt.Sprintf("%08x: %-23s %s", line.Address, byteText, line.Assembly)
}

// NewVerboseLogger builds a trace callback helper that writes detailed execution logs.
func NewVerboseLogger(cpu *CPU, bus AddressBus, writer io.Writer, options VerboseLoggerOptions) *VerboseLogger {
	if writer == nil {
		writer = io.Discard
	}
	return &VerboseLogger{
		cpu:     cpu,
		bus:     bus,
		writer:  writer,
		options: options,
	}
}

// Trace implements TraceCallback; install it with CPU.SetHooks.
func (logger *VerboseLogger) Trace(info TraceInfo) {
	if logger == nil {
		return
	}

	var text strings.Builder
	fmt.Fprintf(&text, "TRACE PC %08x", info.PC)
	if info.Opcode != 0 || len(info.Bytes) >= 2 {
		fmt.Fprintf(&text, " OPCODE %04x", info.Opcode)
	}
	if info.CycleDelta != 0 {
		fmt.Fprintf(&text, " DELTA %d", info.CycleDelta)
	}
	if logger.options.IncludeCycles && logger.cpu != nil {
		fmt.Fprintf(&text, " CYCLES %d", logger.cpu.Cycles())
	}
	if line, err := traceDisassemblyLine(logger.bus, info); err == nil {
		fmt.Fprintf(&text, " %s", line.Assembly)
	} else {
		fmt.Fprintf(&text, " <disassembly unavailable: %v>", err)
	}
	text.WriteByte('\n')

	if logger.options.IncludeRegisters {
		text.WriteString(info.Registers.String())
	}

	for _, memRange := range logger.options.MemoryRanges {
		fmt.Fprintf(&text, "DISASM RANGE %s\n", formatMemoryRangeLabel(memRange, addressMaskOf(logger.bus)))
		lines, err := DisassembleMemoryRange(logger.bus, memRange.Start, memRange.Length)
		if err != nil {
			fmt.Fprintf(&text, "  <error: %v>\n", err)
			continue
		}
		for _, line := range lines {
			fmt.Fprintf(&text, "  %s\n", line.String())
		}
	}

	_, _ = io.WriteString(logger.writer, text.String())
}

// DisassembleInstruction decodes one instruction at the given bus address.
func DisassembleInstruction(bus AddressBus, address uint32) (DisassemblyLine, error) {
	inst, err := decodeInstruction(bus, address)
	if err != nil {
		return DisassemblyLine{}, err
	}
	return lineFromInstruction(inst), nil
}

// DisassembleMemoryRange decodes instructions sequentially until the range is covered.
func DisassembleMemoryRange(bus AddressBus, start uint32, length uint32) ([]DisassemblyLine, error) {
	mask := addressMaskOf(bus)
	start &= mask
	if length == 0 {
		return nil, nil
	}

	lines := make([]DisassemblyLine, 0)
	address := start
	remaining := length
	for remaining > 0 {
		line, err := DisassembleInstruction(bus, address)
		if err != nil {
			return lines, err
		}
		lines = append(lines, line)

		size := uint32(len(line.Bytes))
		if size == 0 {
			return lines, fmt.Errorf("m68kemu: decoded zero-length instruction at %08x", address)
		}

		address = (address + size) & mask
		if size >= remaining {
			break
		}
		remaining -= size
	}

	return lines, nil
}

func lineFromInstruction(inst *m68kdasm.Instruction) DisassemblyLine {
	return DisassemblyLine{
		Address:  inst.Address,
		Bytes:    slices.Clone(inst.Bytes),
		Assembly: inst.Assembly(),
	}
}

// decodeInstruction decodes the instruction at address by reading through the
// bus (which must support Peek).
func decodeInstruction(bus AddressBus, address uint32) (*m68kdasm.Instruction, error) {
	peeker, ok := bus.(interface {
		Peek(Size, uint32) (uint32, error)
	})
	if !ok {
		return nil, fmt.Errorf("m68kemu: disassembly needs a bus with Peek: %w", errors.ErrUnsupported)
	}

	mask := addressMaskOf(bus)
	read := func(addr uint32, p []byte) (int, error) {
		for i := range p {
			value, err := peeker.Peek(Byte, (addr+uint32(i))&mask)
			if err != nil {
				return i, err
			}
			p[i] = byte(value)
		}
		return len(p), nil
	}
	return m68kdasm.DecodeFunc(read, address&mask)
}

// decodeAt prefers decoding the supplied raw bytes and falls back to reading
// through the bus when they are absent or undecodable.
func decodeAt(bus AddressBus, address uint32, raw []byte) (*m68kdasm.Instruction, error) {
	if len(raw) >= 2 {
		if inst, err := m68kdasm.Decode(slices.Clone(raw), address); err == nil {
			return inst, nil
		}
	}
	return decodeInstruction(bus, address)
}

func traceInstructionBytes(bus AddressBus, address uint32, opcode uint16) []byte {
	if inst, err := decodeInstruction(bus, address); err == nil && len(inst.Bytes) != 0 {
		return slices.Clone(inst.Bytes)
	}
	return []byte{byte(opcode >> 8), byte(opcode)}
}

func traceDisassemblyLine(bus AddressBus, info TraceInfo) (DisassemblyLine, error) {
	if info.Mnemonic != "" {
		return DisassemblyLine{
			Address:  info.PC,
			Bytes:    slices.Clone(info.Bytes),
			Assembly: info.Mnemonic,
		}, nil
	}
	inst, err := decodeAt(bus, info.PC, info.Bytes)
	if err != nil {
		return DisassemblyLine{}, err
	}
	return lineFromInstruction(inst), nil
}

func traceInstructionMnemonic(bus AddressBus, address uint32, bytes []byte) string {
	if inst, err := decodeAt(bus, address, bytes); err == nil {
		return inst.Assembly()
	}
	return ""
}

func formatDisassemblyBytes(data []byte) string {
	if len(data) == 0 {
		return ""
	}

	var text strings.Builder
	for i, value := range data {
		if i > 0 {
			text.WriteByte(' ')
		}
		fmt.Fprintf(&text, "%02x", value)
	}
	return text.String()
}

func formatMemoryRangeLabel(memRange MemoryRange, mask uint32) string {
	if memRange.Label != "" {
		return memRange.Label
	}
	if memRange.Length == 0 {
		return fmt.Sprintf("%08x", memRange.Start&mask)
	}
	end := (memRange.Start + memRange.Length - 1) & mask
	return fmt.Sprintf("%08x-%08x", memRange.Start&mask, end)
}

// addressMaskOf returns the address bits bus decodes: those of a *Bus, 24
// for any other AddressBus.
func addressMaskOf(bus AddressBus) uint32 {
	if b, ok := bus.(*Bus); ok {
		return b.AddressMask()
	}
	return 0xffffff
}
