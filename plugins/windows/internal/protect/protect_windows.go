// SPDX-License-Identifier: Apache-2.0

//go:build windows

package protect

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Volumes maps the volume GUID path, in lower case, of each folder a disk task must never touch to
// what it holds: the Windows folder, the agent that started this task, the task's own folder, and the job's
// working, workspace and temp folders. Matching volume GUID paths also catches a volume mounted in a folder.
// It fails rather than leave a folder out.
func Volumes() (map[string]string, error) {
	win, err := windows.GetSystemWindowsDirectory()
	if err != nil {
		return nil, fmt.Errorf("find the Windows folder: %w", err)
	}
	exe, err := os.Executable()
	if err != nil {
		return nil, fmt.Errorf("find this task's own folder: %w", err)
	}
	agent, err := parentExe()
	if err != nil {
		return nil, fmt.Errorf("find the folder of the agent that started this task: %w", err)
	}
	folders := [][2]string{{"the Windows folder", win}, {"this task's own folder", filepath.Dir(exe)}, {"the agent's folder", filepath.Dir(agent)}}
	if wd, err := os.Getwd(); err == nil {
		folders = append(folders, [2]string{"the step's working folder", wd})
	}
	for _, env := range []string{"MZ_TASK_DIR", "MZ_WORKSPACE", "MZ_TEMP"} {
		if v := os.Getenv(env); v != "" {
			folders = append(folders, [2]string{"the agent's folder " + env, v})
		}
	}
	out := map[string]string{}
	for _, f := range folders {
		if strings.HasPrefix(f[1], `\\`) && !strings.HasPrefix(f[1], `\\?\`) {
			continue // a network folder is on no volume of this machine
		}
		v, err := volumeOf(f[1])
		if err != nil {
			return nil, fmt.Errorf("find the volume of %s %s: %w", f[0], f[1], err)
		}
		if k := strings.ToLower(v); out[k] == "" {
			out[k] = f[0] + " " + f[1]
		}
	}
	return out, nil
}

// volumeOf returns the volume GUID path, such as \\?\Volume{...}\, of the volume that holds p.
func volumeOf(p string) (string, error) {
	p16, err := windows.UTF16PtrFromString(p)
	if err != nil {
		return "", err
	}
	mount := make([]uint16, windows.MAX_LONG_PATH)
	if err := windows.GetVolumePathName(p16, &mount[0], uint32(len(mount))); err != nil {
		return "", err
	}
	vol := make([]uint16, 64)
	if err := windows.GetVolumeNameForVolumeMountPoint(&mount[0], &vol[0], uint32(len(vol))); err != nil {
		return "", err
	}
	return windows.UTF16ToString(vol), nil
}

// parentExe returns the program file of the process that started this one: the agent.
func parentExe() (string, error) {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return "", err
	}
	defer windows.CloseHandle(snap)
	me := windows.GetCurrentProcessId()
	e := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	for err = windows.Process32First(snap, &e); err == nil; err = windows.Process32Next(snap, &e) {
		if e.ProcessID != me {
			continue
		}
		h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, e.ParentProcessID)
		if err != nil {
			return "", err
		}
		defer windows.CloseHandle(h)
		buf := make([]uint16, windows.MAX_LONG_PATH)
		n := uint32(len(buf))
		if err := windows.QueryFullProcessImageName(h, 0, &buf[0], &n); err != nil {
			return "", err
		}
		return windows.UTF16ToString(buf[:n]), nil
	}
	return "", errors.New("this process is not in the process list")
}
