# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.0.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/SemVer).

## [Unreleased]

### Added

- The MC68LC040 (`WithModel(M68040)` with `WithoutFPU`) takes the
  unimplemented floating-point instruction exception with the format $4
  frame for its floating-point instructions: the PC of the next
  instruction, the effective address and the PC of the faulted
  instruction, so FPU emulation software can run. Before, they took the
  line-F exception with a format $0 frame
- The reduced MC68040 FPU (`WithReducedFPU`) takes the E1 exceptions of
  implemented instructions as the real chip does. An enabled signaling
  NaN, operand error or division by zero leaves the destination register
  unchanged, and FSAVE in the handler gives the 52-byte frame with E1 that
  the FPSP reads. An FMOVE out takes a signaling NaN or operand error
  after storing its operand, with a format $3 frame: when enabled, and
  for a conversion to an integer always
- `fpu.Trap.Out`: the operand an FMOVE stores before a post-instruction
  exception
- An access error of MOVE16 shows the MOVE16 transfer type (TT 01) and the
  line size in the SSW
- `ExceptionStackFrameFormat4` and `ExceptionStackFrame.EffectiveAddress`,
  which `ReadExceptionStackFrame` fills for the format $3 and $4 frames
- `ErrStateCorrupt`, which the error of `LoadState` wraps for a save state
  that ends early, carries extra bytes, holds an impossible value or has an
  unknown format version. Before, callers could not test for it
- `VPADevice` for 6800-type peripherals such as the Atari ST's ACIAs: on
  the MC68000 and MC68010 their accesses run in step with the E clock.
  Each costs 6 extra cycles, and the first of an instruction also waits 0
  to 9 cycles for the next E clock period, as measured on an Atari ST
- `Bus.Hold`, for another bus master such as the Atari ST's blitter or
  DMA chip: it takes the bus from the CPU for a number of cycles, and the
  CPU starts no instruction or interrupt until they have passed. Holds
  queue, pass with the idle time of STOP, and are kept in save states
- `ResetInstructionDevice`, for a device that the reset pulse of the RESET
  instruction affects differently from `Bus.Reset`: RESET calls its
  `ResetInstruction` in place of `Reset`
- `CPU.RemoveBreakpoint`. Before, a breakpoint could only be replaced, so
  a halting execute breakpoint could not be stepped past and the CPU
  stayed on its slower debug path

### Removed

- The command-level API of package `fpu`: `Decode`, `DecodeFor`,
  `Operation`, `FPU.Execute`, `FPU.Cycles` and `FPU.FrameHeader`. Use
  `FPU.Coprocessor`, whose `Decode`, `Operands`, `Execute` and `Cycles`
  take the command word; `fpu/cir` is now built on it

### Changed

- A `cir.CIR` decodes commands for its FPU's model, as the 68020 path
  does, instead of always for the MC68882. This only matters for an
  MC68040 FPU behind a CIR, which now accepts the MC68040 opmodes
- Error messages start with the package name and are lower case:
  `BusError` and `AddressError` read `m68kemu: bus error at 00040000`
  and `m68kemu: address error at …` instead of `BusError at …`. Test for
  errors with `errors.Is` and `errors.As`, not by their text
- `Bus.Peek` of a device without `Peek`, and disassembly from a bus
  without it, return an error wrapping `errors.ErrUnsupported`
- A save state of an unknown format version is reported with
  `ErrStateCorrupt`
- The CPU's save state has format version 2, which adds the end of a bus
  hold and the MC68000's further prefetched word. `LoadState` still reads
  version 1; earlier releases cannot read version 2
- The MC68000 prefetches the word two ahead of the next instruction where
  the real CPU does, as the bus cycles of the SingleStepTests 68000 suite
  show. The instructions that read, modify and write a memory operand,
  Scc, MOVE from SR, MOVE to -(An), ABCD, SBCD, ADDX and SUBX with -(An),
  and PEA but for absolute addresses fetch it before their write, so they
  do not change it for the next instruction; ADDX.L and SUBX.L fetch it
  between the two words they write. MOVE from memory to an absolute long
  address writes before it fetches the next opcode, so it does change the
  next instruction. Before, every instruction fetched the next opcode
  before its writes and the word after it afterwards
- On the MC68000 and MC68010 an autovectored interrupt is acknowledged in
  step with the E clock, as the device asserts VPA for it: it takes 6 cycles
  more than before, and a wait of 0 to 9 cycles for the next E clock period
  from the start of the acknowledge, 10 cycles after the interrupted
  instruction. Vectored and spurious interrupts keep their 44 cycles

- The MC68000's bus and address error frame holds what the real CPU
  stacks, as the SingleStepTests 68000 suite records it: the address of
  the last prefetched word less 2 as the PC, instead of the PC after the
  words used so far; all 32 bits of the access address; and bits 15-5 of
  the instruction register in the undefined bits of the status word
- On the MC68000 a jump, branch or return to an odd address (JMP, JSR,
  BSR, Bcc, DBcc, RTS, RTR, RTE) takes the address error in that
  instruction, with the target less 4 as the stacked PC; JSR then pushes
  no return address. Before, the error came with the next instruction
- On the MC68000 CLR, Scc and MOVE from SR read their memory operand
  before they write it, as the real CPU does; a device sees the read
- MOVE sets the flags before its write, so an address error frame holds
  them. On the MC68000 the address registers of an instruction that takes
  an address error are left as the real CPU leaves them: MOVE does not
  apply (An)+ and decrements -(An) by 2, writing a long's low word
  first; ADDX and SUBX with -(An) and MOVEM to -(An) also access a
  long's low word first; CMPM increments, and MOVEM (An)+ leaves An 2
  further
- `TestSingleStepTests` checks the emulator against the SingleStepTests
  68000 suite when `M68K_SST_DIR` names its files
- A bus or address error of the MC68000 costs 50 cycles and the time the
  instruction spent before the fault: 4 cycles for each word it
  prefetched or accessed, and its internal time, such as 2 cycles for
  -(An) or an index. It matches every address error case of the suite.
  Before, it cost 50 cycles, or more for MOVEM and the branches

### Fixed

- LINK A7 pushes A7 as decremented for the push, as the manual's
  sequence gives it. Before, it pushed the value from before
- MOVEM (An)+ that loads An from memory leaves the incremented address in
  An, as the manual says. Before, An kept the value loaded into it
- BTST Dn,#<data> takes 10 cycles, as BTST Dn,Dn and the immediate word.
  Before, it took 8
- TAS on memory takes 10 cycles plus the EA time, 4 fewer than before:
  table 8-12 counts the operand read twice. EXG Dn,An takes 6 cycles, as
  the other EXG forms do, not 8
- ABCD, SBCD and NBCD set N from the result's top bit and V when the
  decimal correction changes that bit, and correct digits above 9 as the
  MC68000 does. NBCD leaves Z unchanged for a zero result, as ABCD and
  SBCD do. Before, they cleared N and V, corrected a sum above 0x99
  rather than 0x9f, and NBCD set Z for a zero result
- ABCD and SBCD -(An),-(An) with the same register read two bytes, one
  below the other. Before, they read the same byte twice
- CHK sets Z from Dn, clears V and C, and changes N only when it traps.
  A trap for Dn above the bound takes 38 cycles, 2 fewer than one for a
  negative Dn. Before, CHK cleared N, Z, V and C before its test, and
  both traps took 40 cycles
- DIVU and DIVS leave N and Z unchanged on overflow, and a division by
  zero clears N, Z, V and C. Before, overflow cleared N and Z, and a
  division by zero left the flags alone
- DIVS that overflows only in the sign of its quotient takes the 16 or 18
  cycles of the other overflows, not the time of a whole division
- MOVEP leaves the condition codes alone. Before, it set N and Z and
  cleared V and C
- ADDX.L sets C and X for a carry out of bit 31, and ADDX, SUBX and NEGX
  get V, C and X right for a source of all ones plus X. Before, the sum
  wrapped in 32 bits
- ADDX and SUBX -(An),-(An) with the same register read two operands, one
  below the other. Before, they read the same word twice
- A device may wrap the `BusError` or `AddressError` it returns, for
  example with `fmt.Errorf("uart: %w", m68kemu.BusError(address))`. The
  CPU now takes the bus or address error exception for it, and halts on
  it as a double bus fault. Before, only an unwrapped fault was
  recognized, and `Step` returned a wrapped one as a fatal error
- `NewBus` and `Bus.AddDevice` accept a device whose type is not
  comparable, such as a struct value with a func, slice or map field.
  Before, they panicked with "hash of unhashable type" whenever a memory
  device such as a `RAM` was on the same bus
- `ReadExceptionStackFrame` and `CPU.CurrentExceptionFrame` report the
  `StackPointer` of a frame above 16 MB on the MC68020 and later. Before,
  they cut it to 24 bits although they read the frame at the right address

## [1.10.1] - 2026-12-03

### Changed

- General FPU instructions no longer allocate: the FPU variants of
  `BenchmarkFFT` run without allocations and about 9% faster
- The bus finds devices and fast memory through one page table, and reads,
  writes and peeks, with or without a function code, share one access path
- The save state parts list each field once, for saving and loading. The
  format is unchanged: states saved by v1.10.0 load as before
- The opcode tables are built from effective address categories; the
  opcode map moved to the tests, which check the tables against it. The
  tables are unchanged
- `doc/roadmap.md` lists the open points as next steps

## [1.10.0] - 2026-12-03

### Added

- Trace mode: with T1 set in the SR, the CPU takes the trace exception
  (vector 9) after every instruction, and on the MC68020 and later T0 traces
  instructions that change the program flow or write the SR. The frame is
  the short frame on the MC68000, format $0 on the MC68010 and format $2
  with the traced instruction's address from the MC68020 on. An instruction
  that takes an exception (TRAP, CHK, divide by zero) is traced after its
  handler is entered; illegal and privileged instructions and bus and
  address errors are not traced. A traced STOP resumes. Code that runs
  without a trace bit set keeps its speed
- The halted state: a double bus fault (a bus or address error while the
  CPU stacks the frame of a bus error, address error, interrupt or trace
  exception, or reads its vector, or reads the reset vectors) halts the
  CPU. The error that halts it wraps `ErrHalted` and the fault. A halted CPU
  executes nothing and takes no interrupts until `Reset`: `Step` returns
  `ErrHalted`, `RunCycles` lets the cycles pass with the scheduler running,
  and `RunUntil` stops with `RunStopHalted`. `Halted()` and
  `DebugState().Halted` report it
- Function codes for devices: a device that implements
  `FunctionCodeDevice` gets the CPU's reads and writes through `ReadFC` and
  `WriteFC` with the access's `FunctionCode` (user or supervisor data or
  program, or the space SFC or DFC names for MOVES), for example to answer
  user accesses with a bus error. Exception stacking and the MMUs' table
  searches use the supervisor data space, vector reads the supervisor
  program space. `Bus.ReadFC` and `Bus.WriteFC` make such accesses; `Read`
  and `Write` stay without a function code. A memory device that implements
  `FunctionCodeDevice` is called for every access instead of being read
  directly
- Spurious interrupts: a request with the vector `SpuriousInterrupt`,
  through `RequestInterrupt` or an `IRQSource`, models an interrupt that no
  device acknowledges. The CPU takes vector 24 (`XSpuriousInterrupt`), as
  the real CPU does when the acknowledge cycle ends with a bus error, and
  `InterruptInfo.Spurious` reports it
- Save states: `CPU.SaveState` and `CPU.LoadState` save and restore the
  registers, cycle count, stopped and halted state, queued interrupt
  requests, the MMU including its address translation caches, the
  coprocessors, the scheduler time and every bus device that implements
  `encoding.BinaryMarshaler` and `encoding.BinaryUnmarshaler`. `RAM`,
  `fpu.FPU`, `cir.CIR` and the MMUs of package `mmu` implement them. A
  loaded CPU continues cycle for cycle as the saved one. `LoadState`
  returns `ErrStateMismatch` for a state of a differently built machine and
  leaves everything unchanged on an error. Scheduler events are not saved
- The MC68000's prefetch queue: when the CPU takes an instruction word it
  fetches the word after it, so an instruction that writes the next opcode
  runs the old one next, as on the real CPU. A branch, jump, exception, SR
  write, `SetPC` or `Reset` empties the queue. The prefetches appear on the
  bus, cost wait states like any fetch, and the queue is part of the save
  state. Later models are unchanged
- The MC68010's loop mode: a DBcc that branches back by -4 to a one-word
  loop mode instruction runs the pair without instruction fetches, in the
  times of the MC68010 loop mode tables (9-3 to 9-17 of the M68000 User's
  Manual), takes interrupts only after the DBcc and keeps the looped
  instruction even if it is overwritten. Tracing keeps the CPU out of loop
  mode; loop mode is part of the save state

### Fixed

- A vector table entry of 0 is a jump to address 0. The CPU no longer takes
  the uninitialized interrupt vector (15) for it, which it does only when a
  peripheral supplies vector 15 during the interrupt acknowledge
- A fault while an illegal or unimplemented instruction stacks its frame
  takes the bus or address error instead of returning it from `Step`
- The SR keeps only the bits the model implements ($A71F on the MC68000
  and MC68010, $F71F from the MC68020 on); the others read as zero, so for
  example ANDI/ORI/EORI to CCR and RTR no longer store bits 5-7 of the CCR

## [1.9.1] - 2026-11-30

### Changed

- `BenchmarkFFT` also runs on the MC68040: the Q15 and Q31 variants and the
  native FPU variant on its on-chip FPU
- The README, `doc/roadmap.md` and the `mmu` package documentation describe
  the MC68040, its MMU and its FPU as supported instead of planned

## [1.9.0] - 2026-11-27

### Added

- The MC68040 model (`WithModel(M68040)`): the MC68030 integer unit, the
  68040's
  MOVEC registers, and its MMU (`mmu.MC68040`, built in): three-level
  tables for 4 KB or 8 KB pages from URP and SRP, separate instruction and
  data ATCs and transparent translation registers, PFLUSH(N), PFLUSHA(N)
  and PTESTR/W. Access errors push the format $7 frame (with
  `ExceptionStackFrameFormat7` for `ReadExceptionStackFrame`), address
  errors a format $2 frame. See `doc/mc68040.md`
- The registers `mmu.URP`, `mmu.ITT0`, `mmu.ITT1`, `mmu.DTT0` and
  `mmu.DTT1`
- MOVE16, CINV and CPUSH on the MC68040; without caches, CINV and CPUSH
  only check privilege
- The MC68040's on-chip FPU, on by default (`WithoutFPU` for an MC68LC040,
  `CPU.FPU` to reach it): the FPU of package `fpu` with the new model
  `fpu.MC68040`, which has the MC68040's FSAVE/FRESTORE frames and executes
  the whole MC68881 set
- `fpu.Coprocessor`, the type `FPU.Coprocessor` returns
- The MC68040's FSxxx and FDxxx instructions (FSADD, FDMUL and the others),
  which round to single or double precision
- `WithReducedFPU`: the MC68040's FPU traps the instructions (vector 11,
  format $2) and data types (vector 55, formats $0 and $3) the real chip
  leaves to the M68040FPSP, saves the FPSP's unimplemented-instruction and
  busy frames, and on FRESTORE reports exceptions from them or completes the
  instruction they hand back. `ExceptionStackFrameFormat3` for
  `ReadExceptionStackFrame`

### Changed

- `WithCoprocessor` is rejected on the MC68040, which has no coprocessor
  interface
- Package `fpu` no longer depends on the core, so the core can build the
  MC68040's FPU from it. The memory-mapped coprocessor interface moved to
  the new package `fpu/cir`: `cir.New` and `cir.CIR` replace `fpu.NewCIR`
  and `fpu.CIR` (a breaking change for 68000 machines with a memory-mapped
  FPU). `FPU.Coprocessor` returns `*fpu.Coprocessor` instead of
  `m68kemu.Coprocessor`; it still implements that interface
- The tests use m68kasm v1.6.7, which assembles the MC68040's FSxxx and
  FDxxx instructions, all NBCD memory forms, `DS` and `DCB`; the tests no
  longer encode instructions by hand
- The disassembly in traces uses m68kdasm v1.4.2, which shows the FDBcc and
  PDBcc targets, PTEST's address register and PMOVE of BADn/BACn correctly

## [1.8.1] - 2026-10-15

### Removed

- The `Version` constant, which was not kept up to date; the module's tags
  are the version

## [1.8.0] - 2026-10-13

### Added

- CALLM and RTM on the MC68020 for type $00 module descriptors; type $01
  descriptors and frames, which need access control hardware, and other
  types take the format error exception. See `doc/mc68020.md`
- The MC68030's paged memory management unit, in the new package `mmu`
  and built into every `M68030` CPU (`CPU.MMU`): TC, CRP, SRP, TT0, TT1 and
  MMUSR; transparent translation; table searches with function code lookup,
  short and long, early termination and indirect descriptors, limits,
  write and supervisor protection and the U and M bits; a 22-entry ATC;
  PMOVE, PMOVEFD, PFLUSH, PFLUSHA, PLOAD and PTEST. Page faults are
  restartable bus errors, and invalid MMU registers take the MMU
  configuration exception (`XMMUConfiguration`, vector 56). See
  `doc/mmu.md`
- The MC68851 PMMU for the MC68020 (`WithMC68851`, `mmu.NewMC68851`): DRP,
  PCSR, CAL, VAL, SCC, AC, BAD0-7 and BAC0-7; task aliases and a root
  pointer table; shared and locked entries in a 64-entry ATC; access
  levels; PMOVE with all addressing modes, PFLUSHS, PFLUSHR, PVALID, PBcc,
  PDBcc, PScc, PTRAPcc, PSAVE and PRESTORE; BKPT answered with replacement
  opcodes. The exceptions `XMMUIllegalOperation` (57) and `XMMUAccessLevel`
  (58). `CPU.MMU` returns the `mmu.MMU` interface, which both MMUs
  implement

### Changed

- `WithCoprocessor` rejects ID 0 on an MC68030, which its MMU uses
- The tests use m68kasm v1.6.5, which encodes PTEST with an address
  register, PMOVE immediates and BADn/BACn, PVALID, 4-bit function codes
  and the FDBcc/PDBcc displacement correctly

## [1.7.0] - 2026-10-11

### Added

- `Model` type with the constants `M68000` to `M68040`, the `WithModel`
  option and a `Model()` method on `CPU`. `M68000` and `M68010` are
  implemented; `NewCPU` returns `ErrModelUnsupported` for the others
- MC68010 model (`WithModel(M68010)`): the VBR, SFC and DFC registers
  (new fields in `Registers`); MOVEC, MOVES, RTD and MOVE CCR,<ea>;
  privileged MOVE SR,<ea>; format $0 and $8 exception stack frames; RTE
  with format checking and the format-error exception (`XFormatError`).
  RTE from a bus or address error frame reruns the faulted instruction.
  Timing reuses the MC68000 cycle counts. See `doc/mc68010.md`
- `ExceptionStackFrameFormat0` and `ExceptionStackFrameFormat8`, and the
  `ExceptionStackFrame` fields `VectorOffset`, `DataOutput`, `DataInput`
  and `InstructionInput`; `ReadExceptionStackFrame` decodes the new formats
- `BusAccessInfo.FunctionCode`
- MC68020 and MC68030 models (`WithModel(M68020)`, `WithModel(M68030)`):
  32-bit addresses, scaled-index and memory indirect addressing, MSP/ISP and
  the M bit, CACR and CAAR, the 68020 instructions, misaligned operands,
  format $1, $2 and $B frames with instruction restart after bus faults, and
  the coprocessor interface (`Coprocessor`, `WithCoprocessor`,
  `ErrCoprocessorUnsupported`). Timing is approximate; CALLM/RTM and the
  68030 MMU are not implemented. See `doc/mc68020.md`
- 32-bit buses: `NewCPU` sets the bus to the address width of the model,
  32 bits from the MC68020 on and 24 bits before, and `Bus.AddressMask`
  reports it; `Registers.MSP`, `CACR` and `CAAR`; `ExceptionStackFrameFormat1`, `2`,
  `9`, `A` and `B` with the frame fields `InstructionAddress` and
  `StageBAddress`
- `fpu.FPU.Coprocessor` attaches the FPU to an MC68020 or MC68030, which
  then executes the F-line FPU instructions
- FPU execution timing: `fpu.FPU.Cycles` with a table of typical
  MC68881/MC68882 execution times; `m68kemu.CoprocessorTiming`, through
  which a coprocessor runs concurrently with the 68020/68030 and stalls its
  next instruction until done; `fpu.CIR.Clock`, which makes the
  memory-mapped FPU report busy while a command runs. See `doc/fpu.md`
- `BenchmarkFFT`: a 1024-point FFT in Q15, Q31, SFP004 and native FPU
  variants across the CPU models. See `doc/benchmark_report.md`
- Package `fpu`: an MC68881/MC68882 FPU built on `github.com/jenska/float`,
  with all general instructions, operand formats including packed decimal,
  FMOVECR, condition predicates, exceptions and FSAVE/FRESTORE frames, and
  `fpu.CIR`, its memory-mapped coprocessor interface for 68000 machines
  (Atari Mega ST/STE at `$FFFA40`). See `doc/fpu.md`
- `MemoryDevice`: a device that is plain memory hands the CPU its backing
  store, and the CPU reads, writes and fetches from it directly. `RAM` and
  the new `ROM` (`NewROM`; writes are bus errors) implement it. This works
  for every memory device on the bus, also beside other devices, under an
  overlay and with wait states, which the CPU charges as the bus does
- `Bus.Remap` rebuilds the address decoding after a device changes its
  range or backing store, for example on a bank switch
- `RAM.Load` and `RAM.Bytes` for loading and inspecting memory
- `CPU.SetRegisters` and `CPU.SetPC`
- `ErrBusInUse`: `NewCPU` rejects a bus that already serves a CPU, which
  used to break the first CPU's wait-state accounting silently

### Changed

- **Breaking:** `NewCPU` returns the concrete type `*CPU` instead of the
  `CPU` interface. Code that only calls methods keeps working; code that
  names the type writes `*m68kemu.CPU`, and code that mocked the interface
  defines its own
- **Breaking:** `Registers.D` is `[8]uint32`, like `Registers.A`, instead of
  `[8]int32`. Convert with `int32(regs.D[n])` where a signed value is meant
- **Breaking:** the cycle scheduler works by deadline: the CPU compares its
  cycle counter with the time of the next event and calls into the
  scheduler only when an event is due, instead of on every cycle charge.
  `CycleListener` and `CycleScheduler.AddListener` are removed; a device
  that changes continuously computes its state from `Now()`, which is exact
  also in the middle of an instruction. An attached scheduler used to slow
  the CPU down by 24%, plus more for every listener
- `Step` no longer rebuilds the CPU's cached run modes on every call, about
  16% faster per call. See `doc/benchmark_report.md` for the other effects
  of this rework

- The opcode dispatch tables are built per model on first use and shared by
  every CPU of that model, instead of being package-level arrays pruned in
  place by the first `NewCPU`. The MC68000 table is unchanged
- `CPU` has a new method, `Model()`, which breaks code that implements the
  interface outside this package
- The MC68010 and later run on the same fast execution path as the MC68000
  while no debug hook is active, about 9% faster
- The CPU reads and writes a RAM directly also when other devices share the
  bus, as long as no earlier device overlaps it and no wait states apply.
  The memory-mapped FPU benchmark (SFP004) runs twice as fast
- Coprocessor instructions decode the command word once and no longer
  allocate; the F-line FPU benchmark runs 11% faster
- `fpu.FPU.Execute` returns a slice that stays valid only until the next
  call, and `Coprocessor.Execute` may only use its operand slice during the
  call

### Removed

- **Breaking:** `CPU.SetFastMemory` and `FastRegion`. Implement
  `MemoryDevice` on the memory device instead, and call `Bus.Remap` where
  the fast regions used to be re-installed
- **Breaking:** `CPU.SetTracer`, `SetBusTracer` and `SetExceptionTracer`.
  Use `SetHooks`, starting from `Hooks()` to keep the other callbacks
- **Breaking:** `CPU.RunInstructions`. Use
  `RunUntil(RunUntilOptions{MaxInstructions: n})` or a loop of `Step`

### Fixed

- CPUs running in parallel goroutines corrupted each other's operands: the
  effective-address operand objects were shared package-level values. Every
  CPU now has its own, so separate CPUs (each with its own `Bus`) can run
  concurrently
- `RequestInterrupt` is safe to call from any goroutine, also while the CPU
  runs; it used to race with the CPU's interrupt check

## [1.6.2] - 2026-10-04

### Changed

- Refreshed README and benchmark documentation with Go 1.27.1 results

### Fixed

- Bus lookup on a multi-device bus is fast again: devices that implement both
  `AddressRange` and `Contains` (including `RAM` and `MapDevice` wrappers) had
  fallen back to a linear scan since `Contains` became optional, making a
  64-device lookup about 10x slower. They are page-mapped again, with
  `Contains` still filtering sparse decodes

## [1.6.1] - 2026-10-04

### Fixed

- `MOVEP` swapped its size and direction bits: opmode bit 7 selects register
  to memory and bit 6 a long transfer. A word load ran as a long store and
  so on; the tests passed only because m68kasm before v1.6.0 had the
  mirror-image encoding bug
- Opcode words the MC68000 does not have now raise the illegal-instruction
  exception instead of executing: `MOVE.B`/`CMP.B` from an address register,
  `ADDQ.B`/`SUBQ.B` to one, `LEA`/`PEA` with non-control operands, `TST`
  with PC-relative or immediate operands, `BCHG`/`BCLR`/`BSET` with a
  PC-relative operand and others. A table of the Motorola operation code map
  decides, and a test checks all 65536 opcode words against it
- `MOVE` with a nonexistent destination mode and memory shifts with an
  immediate or nonexistent operand crashed the CPU (index out of range)
- `CHK #<data>,Dn` and `BTST Dn,#<data>` are accepted, as on the 68000

### Changed

- Bumped the `github.com/jenska/m68kasm` test dependency to v1.6.1

## [1.6.0] - 2026-10-03

### Added

- `WithCycleRounding(n)` rounds every instruction's cycles (including the
  exception or interrupt processing it triggers) up to a multiple of `n`, for
  machines such as the Atari ST whose bus only grants the CPU 4-cycle slots

### Fixed

- Instruction timing now matches the M68000 User's Manual (section 8), checked
  by a reference test of about 200 instruction forms. Previously long operands
  in memory, read-modify-write instructions, `LEA`/`PEA`/`JMP`/`JSR`,
  `MOVEM`, `CMP`/`CMPA`/`EOR`, `ADDX.L`, the bit instructions, register shifts
  of longs and `MOVE SR,Dn` were off by 2-12 cycles, and memory shifts to the
  right were timed as register shifts
- Run-time dependent timing: `Bcc` taken/not taken and byte/word
  displacement, `DBcc` condition true/loop/expired, `Scc` true/false,
  `BCHG`/`BCLR`/`BSET` on bits 16-31 of a data register, `MOVEM` per
  addressing mode, and `MULU`/`MULS`/`DIVU`/`DIVS` by operand value (the
  divisions follow Jorge Cwik's exact algorithm) instead of their maxima
- Exceptions that replace an instruction's time with their own (divide by
  zero, CHK, TRAPV, privilege violation, illegal and line A/F opcodes, bus and
  address errors) now advance an attached `CycleScheduler` as well; before,
  only the CPU cycle counter moved, so scheduled devices fell behind. `RESET`
  charges its reset pulse only after the privilege check, so a `RESET` in user
  mode costs 34 cycles instead of 132
- `NBCD` accepts every data-alterable addressing mode, not only `Dn` and
  `-(An)`; the other modes raised an illegal-instruction exception

### Changed

- Bumped `github.com/jenska/m68kdasm` to v1.3.0 and `github.com/jenska/m68kasm`
  to v1.5.0
- Added regression tests covering `BRA`/`BSR.W` and `DBcc` disassembly branch
  targets, guarding against a m68kdasm bug (fixed in v1.3.0) where these were
  computed relative to the wrong base address

## [1.5.0] - 2026-09-08

### Added

- `NewCPU` accepts functional options; `WithDeferredReset` skips the implicit
  reset so callers can finish wiring the bus before the reset vector is read
- `CPU.SetHooks(Hooks)` / `CPU.Hooks()` install or read every observation
  callback in one call
- `CPU.SetFastMemory(...FastRegion)` maps caller-owned flat memory slices that
  the interpreter reads, writes, and fetches from directly, bypassing the bus
  for addresses inside a region; accesses outside every region fall through to
  the bus, writes to a `ReadOnly` region (ROM) also fall through, `WaitStates`
  is charged per access, and regions are bypassed automatically while a
  breakpoint or tracer is active
- `AutoVector` constant for `CPU.RequestInterrupt` / device interrupt requests
- `CPU.SetIRQSource(IRQSource)` — a level-sensitive interrupt line the core
  samples every instruction boundary (`PendingIRQ` / `AckIRQ`), for machines
  whose peripherals hold a line rather than posting one-shot requests
- `CycleScheduler.SetClockRatio(deviceHz, cpuHz)` — run scheduler time and
  listener deltas in a device clock that differs from the CPU clock, carrying
  the sub-cycle remainder (default stays 1:1)
- `ContainsDevice` optional interface for non-contiguous decode

### Changed

- `Device` no longer requires `Contains`. A device is located by implementing
  `AddressRangeDevice` (contiguous, and then page-mapped) or `ContainsDevice`
  (non-contiguous, linear scan); implementing neither now panics at bus
  construction. The bus resolves each device's containment test once instead of
  per access.
- `CPU.RequestInterrupt(level, vector uint8)` — the vector is a plain value now;
  pass `AutoVector` (the zero value) to auto-vector, instead of a `*uint8`
- `NewCPU` takes `*Bus` directly rather than an `AddressBus` interface, so the
  wait-state and fast-RAM paths can no longer be silently bypassed by a custom
  bus type
- `CPU.SetPreTracer` and `CPU.SetInterruptTracer` are removed; set those two
  callbacks through `SetHooks`. `SetTracer`, `SetBusTracer`, and
  `SetExceptionTracer` remain as single-callback convenience setters

### Removed

- Unexported internals that were never part of the intended surface:
  `InterruptController`, `MappedDevice`, `ScheduledEvent`, `WaitHook`,
  `Bus.SetWaitHook` (`Bus.SetWaitStates` is unchanged)

## [1.3.0] - 2026-06-13

### Changed

- Updated the module to target Go 1.26 and applied Go 1.26 modernizers
- Updated m68kasm to v1.3.1
- Converted benchmarks to `testing.B.Loop`
- Refreshed README and benchmark documentation with current Go 1.26.3 results

### Performance

- Cached the single-RAM fast path for buses without wait-state devices
- Reduced normal interpreter hot-path work when tracing and debug history are disabled
- Avoided unnecessary register snapshots and bus-trace bookkeeping in untraced execution

## [1.2.3] - 2026-04-02

### Fixed

- Corrected 68000 Line-A and Line-F exception frames to stack the trapping opcode address
- Expanded validation around USP moves, privilege traps, and supervisor/user stack bank switching

## [1.2.1] - 2026-03-28

### Fixed

- Fixed MOVEM control-mode sequencing
- Added support for address-register sources in ADD and SUB instructions

## [1.2.2] - 2026-03-29

### Fixed

- Enhanced arithmetic and bit operation handling with immediate values
- Added new tests for instruction behavior

## [1.2.0] - 2026-03-28

### Changed

- Updated m68kasm to v1.3.0, adding support for $ in expressions and .w/.l label suffixes
- Updated m68kdasm to v1.0.1, fixing MOVEM register decoding and SWAP instruction handling
- Fixed PC-relative addressing calculation in PEA instruction test

### Dependencies

- github.com/jenska/m68kasm v1.3.0
- github.com/jenska/m68kdasm v1.0.1

## [1.1.0] - 2024-12-01

### Added

- Initial release

## [1.0.1] - 2024-11-15

### Fixed

- Bug fixes

## [1.0.0] - 2024-11-01

### Added

- Initial release
