package kernel

// ref_mask_kernel.go — the kernel's own names are not the reference's.
//
// 12/15 moonds' reference gong-sisi2131/einsteinOS is named as the kernel names its own: its
// directory .einsteinOS/ on the dev branch and its branches einsteinOS/<...>. The mask (3a77701e,
// 11/05: every tracked text file of the dev branch masked, every path holding the reference's name
// renamed) took them for the reference's: each sweep renamed the theory dev_store_theory had just
// stored at .einsteinOS/theory.md ("1 path(s) renamed"), as it would each unit's
// .einsteinOS/verify/<unit>/build.sh and test.sh, and a prompt's branch names counted as 152
// occurrences "left after masking". They are kept out of the mask; for any other reference they
// hold none of its names and nothing changes.

import "strings"

// kernelNames: the kernel's own names that hold the word "einsteinOS", longest first
var kernelNames = []string{".einsteinOS", "einsteinOS/"}

// kernelNameHold: a private-use rune per kernel name, standing for it while the mask runs
func kernelNameHold(i int) string { return string(rune(0xE000 + i)) }

func protectKernelNames(s string) string {
	for i, n := range kernelNames {
		s = strings.ReplaceAll(s, n, kernelNameHold(i))
	}
	return s
}

func restoreKernelNames(s string) string {
	for i, n := range kernelNames {
		s = strings.ReplaceAll(s, kernelNameHold(i), n)
	}
	return s
}

// leftAfterMask: the occurrences of name left in out, the kernel's own names not counted.
func leftAfterMask(out, name string) int {
	return strings.Count(strings.ToLower(protectKernelNames(out)), strings.ToLower(name))
}
