# This tail is assembled after release_contract.py into the standalone bootstrap.
import argparse
import os
import sys
import tempfile

def main():
    parser = argparse.ArgumentParser(description="Fetch a verified HashCrab deployment kit")
    parser.add_argument("--version", default="latest")
    parser.add_argument("--out", type=Path, required=True)
    args = parser.parse_args()
    try:
        dest = args.out.absolute()
        require(not dest.exists() and not dest.is_symlink() and dest.parent.is_dir(), "use a new destination below an existing directory")
        with tempfile.TemporaryDirectory(dir=dest.parent, prefix=".hashcrab-download-") as temp:
            root = Path(temp)
            doc = resolved_bundle(args.version, root)
            kit = root / "kit"
            kit.mkdir()
            extract_package(root / "hashcrab-install.tar.gz", kit)
            (kit / "deployment.json").write_text(json.dumps(doc, indent=2) + "\n")
            kit.rename(dest)
        print(json.dumps({"version": doc["version"], "revision": doc["revision"], "kit": str(dest)}))
        return 0
    except (KeyError, TypeError, ValueError, OSError) as error:
        print(f"hashcrab-bootstrap: {error if type(error) is ValueError else type(error).__name__}", file=sys.stderr)
        return 1

if __name__ == "__main__":
    sys.exit(main())
