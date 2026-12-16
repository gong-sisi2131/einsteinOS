package kernel

// gpu_work.go — whether a dev unit's work is GPU work, measured, and so whether its prompt
// is told the machine's GPUs, their CUDA_VISIBLE_DEVICES and the accelerator toolchain.
//
// Every dev prompt was told them: the [HARDWARE] block (iluvatar0-3, /usr/local/corex/bin/
// nvcc and clang++), "GPUs: 0,1,2,3; usable …" and "the compilers are in /usr/local/corex/bin
// on this machine". For baloon, a CUDA port, that is its work's machine. For moonds, a C++
// project with no GPU code, it was the only GPU anything in the prompt named: 12/16 05:33–07:06
// moonds' unit u05cb99e983 (einsteinOS commit 3, agent/agent.go, a theory with no word of CUDA)
// wrote "inline __global__ void NewInvocationID(...)" into include/moonds/agent/agent.h under
// "// COREX port-checker: device-side NewInvocationID", and the review failed it for a
// never-compiled __global__ added for the port checker — commit 2's u8109caaa85 had done the
// same on 12/15. As 549e5df3 says of "Go 1.26.6": a machine's tools are not the language of
// the work. What the work is, is measured: the unit's reference sources, and the dev repo.
//
// A unit's work is GPU work when
//
//	a reference source it ports is a CUDA file (.cu, .cuh), or
//	the dev repo, at the base the unit starts from, holds a CUDA file, or a CMake file of it
//	declares CUDA (project(… LANGUAGES … CUDA), enable_language(CUDA),
//	find_package(CUDA | CUDAToolkit)).
//
// The dev repo is read where the unit's clone was checked out (runUnit records it); a
// CMakeFiles directory, written by a configure, is not the repo's own. Every literal is a
// format string or a variable below.

import (
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

var (
	// gpuSourceExts: the files whose presence is GPU code
	gpuSourceExts = map[string]bool{".cu": true, ".cuh": true}
	// cmakeDeclaresCUDARe: a CMake file that builds CUDA
	cmakeDeclaresCUDARe = regexp.MustCompile(`(?is)\bproject\s*\([^)]*\bCUDA\b|\benable_language\s*\(\s*CUDA\b|\bfind_package\s*\(\s*CUDA(?:Toolkit)?\b`)
	// gpuWorkSkipDirs: directories of a checkout that are not the repo's own sources
	gpuWorkSkipDirs = map[string]bool{".git": true, "CMakeFiles": true}
)

const (
	// %[1]s the reference source
	gpuWorkRefFmt = "the reference source %[1]s is CUDA"
	// %[1]s the dev repo's file
	gpuWorkDevFileFmt = "the dev repo holds %[1]s"
	// %[1]s the dev repo's CMake file
	gpuWorkDevCMakeFmt = "the dev repo's %[1]s declares CUDA"
	// %[1]s the unit's reference sources
	gpuWorkNoneFmt = "no CUDA file among the unit's reference sources (%[1]s) or in the dev repo, and no CMake file of it declares CUDA"
	// %[1]s the reference sources (dev repo not read)
	gpuWorkNoDirFmt = "no CUDA file among the unit's reference sources (%[1]s); the dev repo's checkout is not known here"
	// %[1]s the reference repo, %[2]s the unit, %[3]s given|withheld, %[4]s why
	gpuWorkLogFmt   = "dev_gpu_facts: %[1]s unit %[2]s: the machine's GPUs and toolchain %[3]s — %[4]s"
	gpuWorkGiven    = "given"
	gpuWorkWithheld = "withheld"

	// the parts of dev_unit_instruction that are the machine's GPUs: %[1]s all, %[2]s usable
	devUnitGPUsLineFmt = "GPUs: %[1]s; usable: %[2]s (CUDA_VISIBLE_DEVICES=%[2]s)\n"
	devUnitGPUEnvPart  = ", with EINSTEINOS_GPUS and CUDA_VISIBLE_DEVICES set to the usable GPUs"
	// %[1]s the toolchain's directories
	devUnitToolchainLineFmt = "the compilers are in %[1]s on this machine.\n"
)

// unitWorksOnGPU: whether the unit's work is GPU work (see the head of this file), and why.
// sources are the reference files the unit ports; devDir the dev repo's checkout, "" when not
// known.
func unitWorksOnGPU(sources []string, devDir string) (bool, string) {
	srcs := append([]string(nil), sources...)
	sort.Strings(srcs)
	for _, s := range srcs {
		if gpuSourceExts[strings.ToLower(path.Ext(s))] {
			return true, fmt.Sprintf(gpuWorkRefFmt, s)
		}
	}
	shown := strings.Join(srcs, " ")
	if devDir == "" {
		return false, fmt.Sprintf(gpuWorkNoDirFmt, shown)
	}
	if ok, why := devRepoHoldsGPU(devDir); ok {
		return true, why
	}
	return false, fmt.Sprintf(gpuWorkNoneFmt, shown)
}

// devRepoHoldsGPU: whether the checkout at dir holds a CUDA file or a CMake file declaring CUDA.
func devRepoHoldsGPU(dir string) (bool, string) {
	why := ""
	_ = filepath.WalkDir(dir, func(p string, e fs.DirEntry, err error) error {
		if err != nil || why != "" {
			return nil
		}
		if e.IsDir() {
			if p != dir && gpuWorkSkipDirs[e.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		rel, _ := filepath.Rel(dir, p)
		rel = filepath.ToSlash(rel)
		name := e.Name()
		if gpuSourceExts[strings.ToLower(filepath.Ext(name))] {
			why = fmt.Sprintf(gpuWorkDevFileFmt, rel)
			return filepath.SkipAll
		}
		if name == "CMakeLists.txt" || strings.HasSuffix(strings.ToLower(name), ".cmake") {
			if st, err := e.Info(); err == nil && st.Size() <= 1<<20 {
				if b, err := os.ReadFile(p); err == nil && cmakeDeclaresCUDARe.Match(b) {
					why = fmt.Sprintf(gpuWorkDevCMakeFmt, rel)
					return filepath.SkipAll
				}
			}
		}
		return nil
	})
	return why != "", why
}

// unitGPUOwnSources: the reference files whose definitions the unit ports — its sources when
// it owns none of them by symbol (an integration unit, a unit measured without symbols).
func unitGPUOwnSources(req UnitRequirements) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range req.Symbols {
		if !seen[s.File] {
			seen[s.File] = true
			out = append(out, s.File)
		}
	}
	if len(out) == 0 {
		return req.Sources
	}
	return out
}
