#include "textflag.h"

TEXT continuous_trampoline<>(SB),NOSPLIT,$0-0
	JMP	libc_mach_continuous_time(SB)

GLOBL	·continuousTrampoline(SB), RODATA, $8
DATA	·continuousTrampoline(SB)/8, $continuous_trampoline<>(SB)

TEXT timebase_trampoline<>(SB),NOSPLIT,$0-0
	JMP	libc_mach_timebase_info(SB)

GLOBL	·timebaseTrampoline(SB), RODATA, $8
DATA	·timebaseTrampoline(SB)/8, $timebase_trampoline<>(SB)
