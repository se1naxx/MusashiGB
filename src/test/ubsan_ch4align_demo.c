/* UBSan demo for the ch4Align type fix (ch4align_fix, revision 2).
 * Shows that the earlier one-line fix still contains a signed-int
 * overflow, while the type-correct fix does not.
 *   old: g.ch4Align = (g.ch4Align + acyc) & 0x3FFFFFFF;        (signed +)
 *   new: g.ch4Align = (int)(((uint32_t)g.ch4Align + (uint32_t)acyc) & 0x3FFFFFFFu);
 * Usage:
 *   cc -O2 -fsanitize=undefined -o ubsan_ch4align_demo ubsan_ch4align_demo.c
 *   ./ubsan_ch4align_demo old   # expect: runtime error (signed integer overflow)
 *   ./ubsan_ch4align_demo new   # expect: clean, same values as old
 * Both start at INT_MAX - 1 (0x7FFFFFFE) and tick 10 times with acyc=2.
 * The overflow happens on tick 1 (0x7FFFFFFE + 2 = 0x80000000).
 * (Starting at INT_MAX - 5 would NOT overflow: 0x7FFFFFFA + 2 fits,
 *  and the mask then keeps every later value in 30-bit range.)
 */
#include <stdio.h>
#include <string.h>
#include <stdint.h>
#include <limits.h>

int main(int argc, char **argv) {
    int is_old = argc > 1 && strcmp(argv[1], "old") == 0;
    int ch4Align = INT_MAX - 1; /* 0x7FFFFFFE */
    for (int k = 1; k <= 10; k++) {
        if (is_old)
            ch4Align = (ch4Align + 2) & 0x3FFFFFFF;
        else
            ch4Align = (int)(((uint32_t)ch4Align + (uint32_t)2) & 0x3FFFFFFFu);
        printf("%s tick %2d: ch4Align=%d (0x%08X)\n",
               is_old ? "old" : "new", k, ch4Align, (unsigned)ch4Align);
    }
    return 0;
}
