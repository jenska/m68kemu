# Roadmap: MC68010 to MC68040

m68kemu emulates the whole family from the MC68000 to the MC68040: the MC68000, MC68010, MC68020, MC68030 and MC68040, the MC68030 and MC68040 MMUs and the MC68851 PMMU, and the MC68881/MC68882 FPU and the MC68040's on-chip FPU. The phases below are all done; this document records how the emulator got there. [Next Steps](#next-steps) lists what is still open.

## Repository Layout

All CPU models stay in this repository and this Go module. The models share
most of the core (effective-address decoding, the bus, exception processing,
the scheduler and most of the instruction set), and the existing tests can
then run against every model. Splitting the models across repositories would
mean fixing the same bug in several places and releasing several modules for
every change to the core.

The coprocessors get their own packages inside the module:

```text

m68kemu/          core: CPU, bus, EA, scheduler, integer instruction set of all models
m68kemu/fpu/      MC68881/MC68882 and the MC68040 FPU (with its reduced mode), built on github.com/jenska/float
m68kemu/fpu/cir/  the memory-mapped coprocessor interface for 68000 machines
m68kemu/mmu/      MC68851, 68030, 68040 PMMUs
```

The core talks to them through small interfaces:

* a coprocessor interface for the F-line (`cpID`) instructions
* an address translator between the CPU and the `Bus`

Without an FPU, F-line opcodes raise the line-F exception. Without an MMU,
addresses are physical. The 68000 path therefore keeps its current speed.

The 80-bit extended-precision arithmetic already lives in its own module,
[github.com/jenska/float](https://github.com/jenska/float), because it is useful
on its own and does not depend on the CPU. `fpu` holds what is specific to the
68881/68882: the registers, opcode decoding, operands, frames and exceptions.

`fpu` needs `float` to keep its rounding and exception state in a value
(`Env`) instead of package-level variables. Each emulated FPU then has its own
FPCR/FPSR state, and several CPUs can run in one process.

## Phases

### 1. Per-model dispatch (done; see [multi_model_dispatch.md](multi_model_dispatch.md))

The opcode handler and cycle tables are package-level globals today, so one
process can only emulate one kind of CPU. This phase replaces them with
immutable tables per model, chosen with `WithModel` when the CPU is created.
The detailed plan is in [multi_model_dispatch.md](multi_model_dispatch.md).

### 2. MC68010 (done; see [mc68010.md](mc68010.md))

A small step that tests whether the phase 1 design holds up:

* the VBR, SFC and DFC registers; the `MOVEC` and `MOVES` instructions
* `RTD`
* `MOVE from SR` becomes privileged; `MOVE from CCR` is added
* stack frames carry a format/vector word (formats $0 and $8), and `RTE`
  understands them
* bus and address errors push the format $8 frame and can be resumed
* loop mode (optional, affects timing only)

The design question here is exception frames: `raiseExceptionWithPC` needs a
frame builder chosen per model.

### 3. MC68020 / MC68030 (done; see [mc68020.md](mc68020.md))

* 32-bit address bus (an address mask per model; the 24-bit MC68EC020 is
  still open, see [More models](#10-more-models))
* the new addressing modes: scaled index, memory indirect, full extension word
* bitfield instructions (`BFxxx`), `CAS`, `CAS2`, `CHK2`, `CMP2`
* 32-bit `MULx.L` and `DIVx.L`, `EXTB.L`, `PACK`, `UNPK`, `TRAPcc`, `BKPT`
* the MSP, ISP and M bit; the CACR and CAAR registers
* `CALLM`/`RTM` (68020 only)
* stack frame formats $1, $2, $9, $A and $B
* coprocessor interface (F-line dispatch to an attached coprocessor)

Exact cycle timing is out of reach once there are caches and a pipeline. From
the 68020 on, timing is an approximation, and the goal is correct behaviour.

### 4. FPU (`m68kemu/fpu`) (done; see [fpu.md](fpu.md))

The FPU does not wait for phase 3. Most of it is independent of the CPU, and
on a 68000 or 68010 the 68881 is a memory-mapped peripheral, so it comes in
three parts; see [fpu.md](fpu.md):

* **4a. FPU core** (done), before phase 3: the MC68881/MC68882 programming model
  (FP0–FP7, FPCR, FPSR, FPIAR) on `float.Env`; all general instructions with
  their arithmetic and transcendental operations; the operand formats .B,
  .W, .L, .S, .D, .X and .P; `FMOVECR`; condition codes, the quotient byte
  and the condition predicates; exceptions and their vectors (48–54);
  `FSAVE`/`FRESTORE` frames.
* **4b. Memory-mapped 68881** (done), before phase 3: the coprocessor interface
  registers (CIRs) as a bus device, for 68000 machines such as the Atari
  Mega ST (SFP004) and Mega STE, which put the FPU at `$FFFA40`.
* **4c. F-line instructions** (done), after phase 3: the 68020's coprocessor
  interface drives the same FPU for `FADD`, `FBcc`, `FScc`, `FDBcc`,
  `FTRAPcc`, `FSAVE`, `FRESTORE` and the rest, with the 68020 addressing
  modes and stack frames.

Tests: `float` covers numerical accuracy against reference values; `fpu`
tests cover decoding, operands, condition codes, frames and exceptions, and
run the routines of a real SFP004 library against the memory-mapped FPU.

Both paths also model the FPU's execution time from a table of typical
MC68881/MC68882 times, with the FPU running concurrently with the CPU.

### 5. PMMU (`m68kemu/mmu`) (done; see [mmu.md](mmu.md))

* MC68030 MMU first: TC, CRP, SRP, TT0/TT1, MMUSR; `PMOVE`, `PFLUSH`,
  `PTEST`, `PLOAD`
* table walk, address translation cache (ATC), bus errors from the MMU with
  restartable frames
* MC68851 as an external coprocessor variant for the 68020
* MC68040 MMU (done in phase 6); it works differently (fixed page sizes,
  separate instruction and data ATCs, `PTEST`/`PFLUSH` variants)

### 6. MC68040 (done; see [mc68040.md](mc68040.md))

* the model with its MMU and the format $7 access error frame (done)
* `MOVE16`, `CINV`, `CPUSH` (done)
* the FPU (done, executing the whole MC68881 set)
* the reduced FPU as an option (done): unimplemented FPU instructions and
  unsupported data types raise exceptions for the operating system's
  floating-point library (the M68040FPSP) to handle
* stack frame formats $3 and $4 (done)
* the MC68LC040 (done): `WithoutFPU` leaves out the FPU, and the
  floating-point instructions take the line-F exception with the format $4
  frame that FPU emulation software reads

## Next Steps

Open points, in order of their use for the emulator's main goal, a complete
Atari ST. None of them is scheduled yet.

### 7. Atari ST bus timing

* **E clock and VPA** (done): 6800-type peripherals, on the ST the keyboard
  and MIDI ACIAs, implement `VPADevice`, and their accesses run in step with
  the E clock (the CPU clock divided by ten): 6 extra cycles, and a wait of
  0 to 9 cycles for the next E clock period on the first access of an
  instruction.
* **Interrupt acknowledge timing** (done): the ST takes the HBL and VBL
  interrupts as autovectors with VPA, so the acknowledge is in step with
  the E clock and its time varies by a few cycles. On the MC68000 and
  MC68010 an autovectored interrupt costs 6 cycles more and waits for the
  next E clock period from the start of the acknowledge. The ST's own bus
  penalties around it (Hatari counts 56 cycles in all) are the machine's.
* **Bus arbitration (BR/BG)** (done): the blitter of the Mega ST and STE
  and the DMA chip take the bus from the CPU with `Bus.Hold`, which keeps
  the CPU off the bus for a number of cycles.
* **The MC68000's further prefetch** (done): the instructions that fetch
  the word two ahead of the next instruction before their writes, and MOVE
  to an absolute long address, which writes before it fetches the next
  opcode, follow the bus cycles of the SingleStepTests 68000 suite.
* **The MC68000's address error frame** (done): the stacked PC, access
  address, status word and the registers left behind match every address
  error case of the SingleStepTests 68000 suite (`TestSingleStepTests`).
* **The MC68000's address error timing** (done): a bus or address error
  costs 50 cycles and what the instruction spent before the fault, as in
  every address error case of the suite.
* **The undefined flags of ABCD, SBCD, NBCD, CHK, DIVU and DIVS** (done):
  they are set as in every case of the suite, with CHK's and DIVS's
  overflow timing.
* **The rest of the SingleStepTests 68000 suite:** the suite is the
  output of an emulator, Clock Signal, not of a real CPU. About 0.5% of
  its cases still differ, where the emulator keeps to other sources or
  the suite looks wrong:
  * ASR by more than the operand size of a negative operand: the suite
    clears C and X, the emulator sets them from the sign bit, as Musashi
    and the current Clock Signal do.
  * ADDQ.L and SUBQ.L to An: the suite takes 6 cycles, the manual and the
    published timing tables 8. Clock Signal times them as ADDA.L from
    memory, apparently by oversight, as it gives ADDA.L from a register 8.
  * Its one division by zero stacks the PC of the DIVU itself; the
    emulator stacks that of the next instruction, as the manual says.
  * Two of its ASL.B cases change all of D2, not only its low byte.
* **The RESET instruction** (done): it calls `Reset` on every device, the
  same as `Bus.Reset` at a cold start, but `ResetInstruction` on a
  `ResetInstructionDevice`, which the reset pulse affects differently.

### 8. Accuracy of the later models

* **MC68010 timing outside loop mode:** the MC68010 uses the MC68000's
  cycle times except in loop mode; its own tables are in section 9 of the
  M68000 User's Manual.
* **Caches:** the MC68020's instruction cache, the MC68030's instruction and
  data caches and the MC68040's caches with the CACR modes are not modelled.
  They matter for timing and for self-modifying code that relies on stale
  cache contents.
* **The MC68040's E3 FPU exceptions** (overflow, underflow and inexact) of
  implemented instructions, with the busy frame the FPSP reads.
* **CALLM/RTM with type $01 module descriptors.**
* **Overlapped FPU execution** of consecutive FPU instructions.

### 9. Tools

* **GDB remote stub,** so that `m68k-elf-gdb` can debug a program in the
  emulator, built on the existing breakpoints, hooks and `DebugState`.
* **Reverse execution:** save states at intervals, and deterministic
  re-execution from the nearest one up to the target.
* **Profiler:** cycles per PC or per function, built on the hooks.

### 10. More models

* **MC68EC020, MC68EC030 and MC68EC040:** the variants with a 24-bit
  address bus (the MC68EC020), without an MMU (the MC68EC030), or without
  an MMU and an FPU (the MC68EC040). The address mask is already chosen
  per model. The MC68LC040, without an FPU, is done (phase 6).
* **MC68060, CPU32 (MC68332) or ColdFire:** each would be a phase of its
  own.

## Testing Across Models

* Each model has its own opcode map (`validFor(model, op)` in the tests), and
  `TestOpcodeTableMatchesMap` holds the dispatch tables to it.
* Instruction and timing tests become table-driven over the models where the
  behaviour is shared.
* Two CPUs of different models can run side by side in one process. That makes
  differential tests possible, for example a 68000 against a 68010 on code
  that should behave the same on both.
