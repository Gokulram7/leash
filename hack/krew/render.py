"""Renders .krew.yaml for a release, the way krew-release-bot does, using the
release's checksums file. Writes the manifest to submit to krew-index.

    python3 hack/krew/render.py v0.3.0 checksums.txt > leash.yaml
"""
import re
import sys
from pathlib import Path

tag, checksums = sys.argv[1], sys.argv[2]
sums = {}
for line in Path(checksums).read_text().splitlines():
    digest, name = line.split()
    sums[name] = digest

tmpl = (Path(__file__).resolve().parents[2] / ".krew.yaml").read_text()
tmpl = "\n".join(l for l in tmpl.splitlines() if not l.startswith("#")) + "\n"


def uri_and_sha(m):
    url = m.group(1).replace("{{ .TagName }}", tag)
    name = url.rsplit("/", 1)[1]
    if name not in sums:
        sys.exit(f"no checksum for {name}")
    return f"uri: {url}\n    sha256: {sums[name]}"


out = re.sub(r'\{\{ addURIAndSha "([^"]+)" \.TagName \}\}', uri_and_sha, tmpl)
out = out.replace("{{ .TagName }}", tag)
if "{{" in out:
    sys.exit("unrendered template left")
sys.stdout.write(out)
