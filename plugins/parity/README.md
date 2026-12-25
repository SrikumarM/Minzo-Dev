# Option parity lists

Each `.txt` file lists the options of one source module, so `go test ./parity/` can check that its task has an input for each.
- Folders: `builtin/`, `windows/` and `iis/` hold one file per module, named after the module (`builtin/copy.txt`).
- Lines that are blank or start with `#` are ignored. Each file starts with an SPDX comment line.
- The first other line is `task: <TaskName>`, the task in `linux/`, `windows/` or `common/` that copies the module.
- Every later line is one option, written as the task's camelCase input name (`remote_src` becomes `remoteSrc`).
- Where an existing task already covers an option under another name, the line uses that input name, and a `#` line says so.
- An option the task will never have is written `<name> skip: <reason>`, for example `decrypt skip: no vault`.
- The test fails when an option is neither an input of the task.yaml nor skipped. A task that is not built yet is only logged.
- Lists were written from memory of the public module pages. Lines with a `# low confidence` note need a check against the page.
