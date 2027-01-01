#!/usr/bin/env python3
"""Build the allowlisted Linux installer and the compatible ZIP."""
import argparse
from datetime import datetime, timezone
import gzip
import json
from pathlib import Path
import tarfile
import zipfile

from release_contract import SOURCE, ROLES, digest_file, manifest, semver

BASE = Path(__file__).resolve().parents[2]
FILES = {
    "deploy.sh": "deploy/stage05/deploy.sh",
    "deploy.py": "deploy/stage05/deploy.py",
    "host.py": "deploy/stage05/host.py",
    "public_probe.py": "deploy/stage05/public_probe.py",
    "gateway.py": "deploy/stage05/gateway.py",
    "stack.py": "deploy/stage05/stack.py",
    "release_contract.py": "deploy/stage05/release_contract.py",
    "compose.yaml": "deploy/stage05/compose.yaml",
    ".env.example": "deploy/stage05/.env.example",
    "inputs/lab.yaml": "config/lab.twins.yaml",
    "inputs/twin-plan.json": "content/twins/twin-plan.json",
    "RUNBOOK.md": "docs/stage-05/RUNBOOK.md",
}
for group, names in {
    "soak": ("soak.py", "plan.py", "checkpoint.py", "runner.py", "operations.py",
             "finalization.py", "fixture.py", "backend.py", "plan.json", "README.md"),
    "offload": ("export.py", "pull.py", "Install-Pull.ps1", "README.md"),
}.items():
    for name in names:
        FILES[f"{group}/{name}"] = f"tools/stage06/{group}/{name}"

if json.loads((BASE / FILES["soak/plan.json"]).read_text())["approved"] is not False:
    raise ValueError("an approved load plan cannot be distributed")

for doc in ("directions.json", "records.json", "sources.json", "review-receipts.json", "similarity-decisions.json"):
    FILES["inputs/editorial/" + doc] = "content/editorial/" + doc


def package(args):
    semver(args.version)
    folder = args.out
    folder.mkdir()
    epoch = args.epoch
    files = {name: BASE / path for name, path in FILES.items()}
    files["hashcrab"] = args.binary
    names = []
    tarname = "hashcrab-install.tar.gz"
    with (folder / tarname).open("wb") as raw, gzip.GzipFile(fileobj=raw, filename="", mode="wb", mtime=epoch) as gzipfile:
        with tarfile.open(fileobj=gzipfile, mode="w") as bundle:
            for name, path in sorted(files.items()):
                item = tarfile.TarInfo(name)
                item.size = path.stat().st_size
                item.mode = 0o755 if name in ("hashcrab", "deploy.sh") else 0o644
                item.mtime = epoch
                with path.open("rb") as stream:
                    bundle.addfile(item, stream)
    names.append(tarname)
    legacy = f"hashcrab-{args.version}-linux-amd64.zip"
    prefix = f"hashcrab-{args.version}"
    legacy_inputs = {
        "hashcrab-linux-amd64": args.binary,
        "README.md": BASE / "README.md",
        "config/lab.twins.yaml": BASE / "config/lab.twins.yaml",
        "docs/stage-04/RUNBOOK.md": BASE / "docs/stage-04/RUNBOOK.md",
        "go.mod": BASE / "go.mod",
    }
    for key, path in files.items():
        if key.startswith("inputs/editorial/") or key == "inputs/twin-plan.json":
            legacy_inputs["content/" + key.removeprefix("inputs/")] = path
    for section in ("deploy/config", "deploy/twins-systemd", "deploy/systemd", "deploy/logrotate", "deploy/nginx",
                    "deploy/observation", "deploy/tmpfiles", "schemas"):
        for item in (BASE / section).rglob("*"):
            if item.is_file() and item.suffix not in (".key", ".env", ".pem", ".log"):
                legacy_inputs[item.relative_to(BASE).as_posix()] = item
    for name in ("install.sh", "bootstrap.sh", "preflight.sh", "install-twins.sh", "preflight-twins.sh", "twins-switch.sh"):
        legacy_inputs["deploy/" + name] = BASE / "deploy" / name
    stamp = datetime.fromtimestamp(epoch, timezone.utc).timetuple()[:6]
    with zipfile.ZipFile(folder / legacy, "w", compression=zipfile.ZIP_DEFLATED) as archive:
        for name, path in sorted(legacy_inputs.items()):
            z = zipfile.ZipInfo(prefix + "/" + name, stamp)
            z.create_system = 3
            z.external_attr = (0o100755 if name.endswith(".sh") or name == "hashcrab-linux-amd64" else 0o100644) << 16
            archive.writestr(z, path.read_bytes(), compress_type=zipfile.ZIP_DEFLATED)
        archive.writestr(prefix + "/SOURCE_COMMIT", args.revision + "\n")
    names.append(legacy)
    (folder / (legacy + ".sha256")).write_text(f"{digest_file(folder / legacy)}  {legacy}\n")
    (folder / f"hashcrab-{args.version}-manifest.json").write_text(json.dumps(
        dict(schema="hashcrab-release.v1", version=args.version, sourceCommit=args.revision,
             toolchain=args.toolchain, artifactSha256=digest_file(folder / legacy)), indent=2) + "\n")
    names.extend([legacy + ".sha256", f"hashcrab-{args.version}-manifest.json"])
    bootstrap = "#!/usr/bin/env python3\n" + (BASE / "deploy/stage05/release_contract.py").read_text() + \
        "\n" + (BASE / "deploy/stage05/bootstrap_tail.py").read_text()
    (folder / "bootstrap.sh").write_text(bootstrap)
    names.append("bootstrap.sh")
    for evidence in args.evidence:
        target = folder / evidence.name
        if target.exists():
            raise ValueError("duplicate evidence filename")
        target.write_bytes(evidence.read_bytes())
        names.append(target.name)
    (folder / "SHA256SUMS").write_text("".join(f"{digest_file(folder / name)}  {name}\n" for name in sorted(names)))
    names.append("SHA256SUMS")
    doc = manifest(dict(schema="hashcrab-deployment.v1", product="hashcrab", platform="linux/amd64", source=SOURCE,
                        version=args.version, revision=args.revision, installer=1, database="twins-sqlite.v1",
                        config="baseline-config.v1", ci=f"{SOURCE}/actions/runs/{args.ci_run}",
                        images={role: f"{name}@sha256:{getattr(args, role)}" for role, name in ROLES.items()},
                        assets={name: {"url": f"{SOURCE}/releases/download/{args.version}/{name}",
                                       "sha256": digest_file(folder / name), "size": (folder / name).stat().st_size}
                                for name in names}))
    (folder / "deployment.json").write_text(json.dumps(doc, indent=2) + "\n")


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    for key in ("version", "revision", "app", "reader", "ci-run", "toolchain"):
        parser.add_argument("--" + key, required=True)
    parser.add_argument("--binary", type=Path, required=True)
    parser.add_argument("--out", type=Path, required=True)
    parser.add_argument("--epoch", type=int, required=True)
    parser.add_argument("--evidence", type=Path, action="append", default=[])
    package(parser.parse_args())
