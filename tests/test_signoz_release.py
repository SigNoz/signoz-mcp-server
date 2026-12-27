"""Pre-release must leave a reproducible casting or stop without changing it."""

import json

import pytest

import signoz_release

OLD = "sha256:" + "a" * 64
INDEX = "sha256:" + "b" * 64
COLLECTOR = "sha256:" + "e" * 64
MODULE = "github.com/SigNoz/signoz-otel-collector v0.140.0-rc.1"
CASTING = f"""  signoz:
    spec:
      image: signoz/signoz@{OLD}
      version: v0.150.9
  ingester:
    spec:
      image: signoz/signoz-otel-collector@{COLLECTOR}
      version: v0.140.0-rc.1
"""


@pytest.fixture
def casting(tmp_path):
    path = tmp_path / "casting.yaml"
    path.write_text(CASTING)
    return path


@pytest.fixture
def upstream(monkeypatch):
    release = {"tag_name": "v0.150.10", "draft": False, "prerelease": False}
    image = {
        "name": "v0.150.10",
        "digest": INDEX,
        "images": [
            {"os": "linux", "architecture": "amd64", "digest": "sha256:" + "c" * 64},
            {"os": "linux", "architecture": "arm64", "digest": "sha256:" + "d" * 64},
        ],
    }
    workflow = signoz_release.INTEGRATION.format(tag="v0.150.10")
    responses = {
        signoz_release.LATEST: release,
        f"{signoz_release.REPOSITORIES}/signoz/tags/v0.150.10": image,
        f"{signoz_release.REPOSITORIES}/signoz-otel-collector/tags/v0.140.0-rc.1": {
            **image,
            "name": "v0.140.0-rc.1",
            "digest": COLLECTOR,
        },
        workflow: "        signoz-otel-collector-version:\n          - v0.140.0-rc.1\n",
    }

    def fetch(url):
        return responses[url] if url == workflow else json.dumps(responses[url])

    monkeypatch.setattr(signoz_release, "fetch", fetch)
    return release, image, responses


def test_pins_the_manifest_list_and_leaves_the_collector_untouched(casting, upstream):
    assert signoz_release.update(casting, MODULE) == ("v0.150.10", INDEX)
    updated = casting.read_text()
    assert f"image: signoz/signoz@{INDEX}\n      version: v0.150.10" in updated
    assert f"image: signoz/signoz-otel-collector@{COLLECTOR}\n      version: v0.140.0-rc.1" in updated
    signoz_release.update(casting, MODULE)
    assert casting.read_text() == updated


@pytest.mark.parametrize(
    "bad_release", [{"draft": True}, {"prerelease": True}, {"tag_name": "v0.150.11-rc.1"}, {"tag_name": "v0.150.8"}]
)
def test_refuses_an_unstable_release_or_downgrade(casting, upstream, bad_release):
    release, _, _ = upstream
    release.update(bad_release)
    with pytest.raises(ValueError, match="stable|downgrade"):
        signoz_release.update(casting, MODULE)
    assert casting.read_text() == CASTING


@pytest.mark.parametrize("incomplete", [{"images": [{"os": "linux", "architecture": "amd64"}]}, {"digest": None}])
def test_requires_a_manifest_digest_for_both_linux_images(casting, upstream, incomplete):
    _, image, _ = upstream
    image.update(incomplete)
    with pytest.raises(ValueError, match="amd64 and arm64"):
        signoz_release.update(casting, MODULE)
    assert casting.read_text() == CASTING


@pytest.mark.parametrize(
    "module,contents",
    [
        ("github.com/SigNoz/signoz-otel-collector v0.139.0", CASTING),
        (MODULE, CASTING.replace(COLLECTOR, OLD)),
        (MODULE, CASTING.replace("v0.140.0-rc.1", "v0.139.0")),
    ],
    ids=["schema-module", "image-digest", "image-version"],
)
def test_stops_before_pinning_the_backend_if_schema_or_test_image_drift(casting, upstream, module, contents):
    casting.write_text(contents)
    with pytest.raises(ValueError, match=r"signoz-otel-collector:v0.140.0-rc.1.*go.mod.*casting.yaml"):
        signoz_release.update(casting, module)
    assert casting.read_text() == contents


def test_multiple_migration_targets_require_review(casting, upstream):
    release, _, responses = upstream
    workflow = signoz_release.INTEGRATION.format(tag=release["tag_name"])
    responses[workflow] += "          - v0.141.0\n"
    with pytest.raises(ValueError, match="signoz-otel-collector-version"):
        signoz_release.update(casting, MODULE)
    assert casting.read_text() == CASTING
