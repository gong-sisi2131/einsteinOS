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
//
// 12/17 11:58–15:06 the kernel's done marker went the same way: EINSTEINOS_DONE holds the
// reference's name in capitals, and dev_unit_2 of u7798a30cbc (7dd9ed70) was told to end with
// "REF_DONE". It wrote that at the end of 19 of its 20 rounds; HasDoneMarker reads
// EINSTEINOS_DONE, so no done line of it was ever verified (no dev_preverify, no "done marker
// seen" in the log), and it ran to its round limit taking the silence for a plan with no conv
// field, then for theory it had to fetch — the four theory files behind three lean_copied.
// The marker is one of the kernel's names.
//
// So are the commands a conversation runs to start and read conversations: the same prompt
// showed "ref spawn work" and "ref conv <addr> files", and the conversation's "ref conv
// 7683d918-9c0 files" was no command the kernel answers (HandleEinsteinCommand reads
// einsteinCmd).
//
// And a plan file's name: devStatePlanPath names it by its branch with the slashes made __, so
// .einsteinOS/plans/einsteinOS__dev-f3a51a1b97.json reached the conversation, in what this machine
// printed of its git show of the state branch, as Ref__dev-f3a51a1b97.json — a file the kernel
// had never written, and the conversation took the kernel for renaming its own files.

import "strings"

// kernelNames: the kernel's own names that hold the word "einsteinOS" in some casing; a name
// another one holds comes after it (.einsteinOS before einsteinOS/)
var kernelNames = []string{DoneMarker, einsteinCmd + " spawn", einsteinCmd + " conv", ".einsteinOS", kernelBranchPrefix,
	strings.ReplaceAll(kernelBranchPrefix, "/", "__")} // a plan file's name (devStatePlanPath)

// kernelBranchPrefix: what the kernel's branches on a dev repository start with
const kernelBranchPrefix = "einsteinOS/"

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
