# SPDX-License-Identifier: Apache-2.0
"""MkDocs hook for the documentation site (mkdocs.yml).

The pages under docs/ stay plain Markdown, because GitHub and the in-app Guide read them as they
are. What only the site needs is done here, at build time, on each page's links:

- A link to a file outside docs/ (../deploy/..., ../examples/..., ../LICENSE) points at that file
  in the repository, so the site has no broken links. Without REPO_URL it keeps only its text.
- A link to a page the site leaves out (exclude_docs) or that is not in the checkout (the
  gitignored docs/adr/) keeps its text and loses the link.
"""

import os
import posixpath
import re

LINK = re.compile(r"\[([^\]\n]*)\]\(([^)\s#]+)((?:#[^)\s]*)?)\)")


def on_page_markdown(markdown, page, config, files, **kwargs):
    repo = (config.get("repo_url") or "").rstrip("/")
    root = os.path.dirname(os.path.abspath(config.config_file_path))
    docs = os.path.relpath(config["docs_dir"], root).replace(os.sep, "/")
    base = posixpath.join(docs, posixpath.dirname(page.file.src_uri))

    def fix(m):
        text, target, anchor = m.groups()
        if re.match(r"^[a-z][a-z0-9+.-]*:", target) or target.startswith("/"):
            return m.group(0)
        path = posixpath.normpath(posixpath.join(base, target))
        if path.startswith(".."):
            return m.group(0)
        if path == docs or path.startswith(docs + "/"):
            rel, full = path[len(docs) + 1:], os.path.join(root, path)
            if rel and not os.path.exists(full):
                return text
            if os.path.isfile(full):
                f = files.get_file_from_path(rel)
                if f is None or f.inclusion.is_excluded():
                    return text
            return m.group(0)
        if not repo:
            return text
        kind = "tree" if os.path.isdir(os.path.join(root, path)) else "blob"
        return f"[{text}]({repo}/{kind}/main/{path}{anchor})"

    return LINK.sub(fix, markdown)
