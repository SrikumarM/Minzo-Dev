// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"

	"minzo.dev/plugins/internal/infoout"
	"minzo.dev/plugins/internal/task"
)

// machine is the one read WinPartitionInfo makes: every partition, each as the JSON object partitionScript writes.
type machine interface {
	Partitions() ([]json.RawMessage, error)
}

var inputNames = []string{"diskNumber", "partitionNumber", "driveLetter"}

// selector holds the inputs; -1 or "" means the input is not set.
type selector struct {
	disk, partition int
	letter          string
}

// key is the part of a partition the inputs select on.
type key struct {
	DiskNumber      int    `json:"diskNumber"`
	PartitionNumber int    `json:"partitionNumber"`
	DriveLetter     string `json:"driveLetter"`
}

func (s selector) matches(k key) bool {
	return (s.disk < 0 || k.DiskNumber == s.disk) && (s.partition < 0 || k.PartitionNumber == s.partition) &&
		(s.letter == "" || strings.EqualFold(k.DriveLetter, s.letter))
}

// number reads an optional whole number input from lo to hi; -1 when it is empty.
func number(name string, lo, hi int) (int, error) {
	v := task.Input(name)
	if v == "" {
		return -1, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < lo || n > hi {
		return 0, fmt.Errorf("the input %s is %q, not a whole number from %d to %d", name, v, lo, hi)
	}
	return n, nil
}

// readInputs checks every input before anything is read.
func readInputs() (selector, error) {
	var s selector
	var err error
	if s.disk, err = number("diskNumber", 0, math.MaxUint16); err != nil {
		return s, err
	}
	if s.partition, err = number("partitionNumber", 1, math.MaxUint16); err != nil {
		return s, err
	}
	if s.letter = task.Input("driveLetter"); s.letter != "" {
		if len(s.letter) != 1 || !('a' <= s.letter[0]|0x20 && s.letter[0]|0x20 <= 'z') {
			return s, fmt.Errorf("the input driveLetter is %q, not one letter such as E", s.letter)
		}
		if s.disk >= 0 || s.partition >= 0 {
			return s, errors.New("the input driveLetter cannot be used with diskNumber or partitionNumber")
		}
	}
	return s, nil
}

func run(m machine) error {
	s, err := readInputs()
	if err != nil {
		return err
	}
	all, err := m.Partitions()
	if err != nil {
		return fmt.Errorf("read the partitions: %w", err)
	}
	found := []json.RawMessage{}
	for _, p := range all {
		var k key
		if err := json.Unmarshal(p, &k); err != nil {
			return fmt.Errorf("read the partitions: %w", err)
		}
		if s.matches(k) {
			found = append(found, p)
		}
	}
	task.Log("%d of the %d partitions match", len(found), len(all))
	n := len(found)
	return infoout.Write("WinPartitionInfo", map[string]any{"partitions": found},
		map[string]string{"exists": strconv.FormatBool(n > 0), "count": strconv.Itoa(n)})
}
