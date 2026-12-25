// SPDX-License-Identifier: Apache-2.0

// LinuxFind lists the entries under folders on the agent's machine that match the given tests, changing nothing.
// The list goes to a JSON file in MZ_TEMP (resultFile) and, when small enough, the json output.
package main

import "minzo.dev/plugins/internal/infoout"

func main() { infoout.Main(run) }
