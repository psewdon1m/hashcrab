"""Release discovery and input validation shared by bootstrap, deploy and CI."""
import hashlib
import json
import os
from pathlib import Path, PurePosixPath
import re
import tarfile
from urllib.error import HTTPError
from urllib.parse import urlsplit
from urllib.request import HTTPRedirectHandler, Request, build_opener

REPO = "psewdon1m/hashcrab"
SOURCE = f"https://github.com/{REPO}"
API = f"https://api.github.com/repos/{REPO}"
ROLES = {"app": f"ghcr.io/{REPO}", "reader": f"ghcr.io/{REPO}-reader"}
VERSION = re.compile(r"v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\Z")
SHA = re.compile(r"[0-9a-f]{40}\Z")
DIGEST = re.compile(r"[0-9a-f]{64}\Z")
MAX_ARCHIVE = 100 * 1024 * 1024
GH_HOSTS = {"api.github.com", "github.com", "release-assets.githubusercontent.com", "objects.githubusercontent.com"}


def require(ok, message):
    if not ok:
        raise ValueError(message)


def semver(version):
    m = VERSION.fullmatch(version)
    require(m, "a stable release version is required")
    return tuple(map(int, m.groups()))


def digest_file(path):
    with path.open("rb") as stream:
        return hashlib.file_digest(stream, "sha256").hexdigest()


class BoundedRedirects(HTTPRedirectHandler):
    max_redirections = 4
    max_repeats = 1

    def redirect_request(self, req, fp, code, msg, headers, newurl):
        checked_https(newurl)
        return super().redirect_request(req, fp, code, msg, headers, newurl)


def checked_https(url):
    u = urlsplit(url)
    require(u.scheme == "https" and u.netloc in GH_HOSTS and not u.fragment,
            "unexpected release download origin")


def response(url):
    checked_https(url)
    req = Request(url, headers={"User-Agent": "HashCrab-release-client", "Accept": "application/vnd.github+json"})
    if url.startswith(API + "/"):
        token = os.environ.get("HASHCRAB_GITHUB_API_TOKEN")
        if token:
            require(token.isascii() and token.isprintable() and not any(ch.isspace() for ch in token),
                    "invalid characters in GitHub API token")
            req.add_unredirected_header("Authorization", "Bearer " + token)
    try:
        return build_opener(BoundedRedirects()).open(req, timeout=30)
    except HTTPError as error:
        limited = error.headers is not None and error.headers.get("X-RateLimit-Remaining") == "0"
        detail = " (API rate limit reached)" if limited else ""
        raise ValueError(f"{urlsplit(url).netloc} returned HTTP {error.code}{detail} for the release resource") from error


def fetch_json(url):
    with response(url) as stream:
        body = stream.read(2 * 1024 * 1024 + 1)
    require(len(body) <= 2 * 1024 * 1024, "GitHub response exceeds the size limit")
    return json.loads(body)


def release(version):
    endpoint = "latest" if version == "latest" else f"tags/{version}"
    if version != "latest":
        semver(version)
    value = fetch_json(f"{API}/releases/{endpoint}")
    tag = value["tag_name"]
    semver(tag)
    require(not value["draft"] and not value["prerelease"] and (version == "latest" or version == tag),
            "GitHub release is not the requested stable version")
    require(value["html_url"] == f"{SOURCE}/releases/tag/{tag}", "unexpected GitHub release source")
    return value


def assets(value):
    tag = value["tag_name"]
    result = {}
    for item in value["assets"]:
        name = item["name"]
        require(name not in result and re.fullmatch(r"[a-zA-Z0-9._-]+", name), "invalid release asset name")
        require(item["browser_download_url"] == f"{SOURCE}/releases/download/{tag}/{name}", "unexpected asset URL")
        result[name] = item
    return result


def asset_digest(asset):
    label = asset.get("digest", "")
    require(isinstance(label, str) and label.startswith("sha256:") and DIGEST.fullmatch(label[7:]),
            "release asset has no trusted GitHub digest")
    require(isinstance(asset["size"], int) and 0 < asset["size"] <= MAX_ARCHIVE, "invalid release asset size")
    return label[7:]


def download(asset, dest):
    want = asset_digest(asset)
    try:
        received = 0
        with dest.open("xb") as output, response(asset["browser_download_url"]) as stream:
            while chunk := stream.read(1024 * 128):
                received += len(chunk)
                require(received <= asset["size"], "asset exceeds the announced size")
                output.write(chunk)
        require(received == asset["size"] and digest_file(dest) == want, "release asset integrity check failed")
    except BaseException:
        dest.unlink(missing_ok=True)
        raise


def manifest(doc, tag=None, sha=None):
    require(doc.get("schema") == "hashcrab-deployment.v1" and doc.get("source") == SOURCE and
            doc.get("product") == "hashcrab" and doc.get("platform") == "linux/amd64", "unknown deployment contract")
    version = doc["version"]
    semver(version)
    require((tag is None or version == tag) and SHA.fullmatch(doc["revision"]) and
            (sha is None or doc["revision"] == sha), "release source revision or version mismatch")
    require(doc.get("installer") == 1 and doc.get("config") == "baseline-config.v1" and
            doc.get("database") == "twins-sqlite.v1", "incompatible deployment contract")
    require(set(doc["images"]) == ROLES.keys(), "incomplete image set")
    for role, name in ROLES.items():
        ref = doc["images"][role]
        require(ref.startswith(f"{name}@sha256:") and DIGEST.fullmatch(ref.rsplit(":", 1)[-1]),
                f"invalid {role} image reference")
    require(doc["ci"].startswith(f"{SOURCE}/actions/runs/") and doc["ci"].rsplit("/", 1)[-1].isdigit(),
            "invalid CI evidence reference")
    for name, artifact in doc["assets"].items():
        require(re.fullmatch(r"[a-zA-Z0-9._-]+", name) and 0 < artifact["size"] <= MAX_ARCHIVE and
                DIGEST.fullmatch(artifact["sha256"]) and
                artifact["url"] == f"{SOURCE}/releases/download/{version}/{name}", "invalid artifact contract")
    require({"hashcrab-install.tar.gz", f"hashcrab-{version}-linux-amd64.zip", "bootstrap.sh", "SHA256SUMS"} <=
            set(doc["assets"]), "missing deployment assets")
    return doc


def source_revision(tag):
    value = fetch_json(f"{API}/git/ref/tags/{tag}")["object"]
    for _ in range(4):
        kind, sha = value["type"], value["sha"]
        require(SHA.fullmatch(sha), "invalid tag source revision")
        if kind == "commit":
            return sha
        require(kind == "tag", "release tag does not lead to a commit")
        value = fetch_json(f"{API}/git/tags/{sha}")["object"]
    raise ValueError("release tag chain is too long")


def resolved_bundle(version, directory):
    value = release(version)
    tag = value["tag_name"]
    files = assets(value)
    download(files["deployment.json"], directory / "deployment.json")
    doc = manifest(json.loads((directory / "deployment.json").read_text()), tag, source_revision(tag))
    for name, artifact in doc["assets"].items():
        require(asset_digest(files[name]) == artifact["sha256"] and files[name]["size"] == artifact["size"],
                "GitHub metadata and deployment manifest disagree")
    download(files["hashcrab-install.tar.gz"], directory / "hashcrab-install.tar.gz")
    return doc


def extract_package(archive, dest):
    names = set()
    unpacked = 0
    with tarfile.open(archive, mode="r|gz") as package:
        for item in package:
            path = PurePosixPath(item.name)
            require(not path.is_absolute() and path.parts and ".." not in path.parts and
                    str(path) == item.name.rstrip("/") and item.name not in names and
                    re.fullmatch(r"[a-zA-Z0-9_./-]+", item.name) and (item.isfile() or item.isdir()),
                    "unsafe entry in installer archive")
            names.add(item.name)
            unpacked += item.size
            require(len(names) <= 100 and unpacked <= MAX_ARCHIVE * 2, "installer exceeds extraction limits")
            target = dest.joinpath(*path.parts)
            if item.isdir():
                target.mkdir(parents=True, exist_ok=True)
                continue
            target.parent.mkdir(parents=True, exist_ok=True)
            with package.extractfile(item) as src, target.open("xb") as output:
                while chunk := src.read(128 * 1024):
                    output.write(chunk)
            target.chmod(0o755 if item.mode & 0o111 else 0o644)
