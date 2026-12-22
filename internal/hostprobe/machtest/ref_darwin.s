#include "textflag.h"

TEXT absolute_trampoline<>(SB),NOSPLIT,$0-0
	JMP	ref_mach_absolute_time(SB)

GLOBL	·absolutePC(SB), RODATA, $8
DATA	·absolutePC(SB)/8, $absolute_trampoline<>(SB)

TEXT continuous_trampoline<>(SB),NOSPLIT,$0-0
	JMP	ref_mach_continuous_time(SB)

GLOBL	·continuousPC(SB), RODATA, $8
DATA	·continuousPC(SB)/8, $continuous_trampoline<>(SB)

TEXT timebase_trampoline<>(SB),NOSPLIT,$0-0
	JMP	ref_mach_timebase_info(SB)

GLOBL	·timebasePC(SB), RODATA, $8
DATA	·timebasePC(SB)/8, $timebase_trampoline<>(SB)
