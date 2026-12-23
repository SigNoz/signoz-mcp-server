"""Pre-release must leave a reproducible casting or stop without changing it."""

import pytest

import signoz_release

OLD = "sha256:" + "a" * 64
INDEX = "sha256:" + "b" * 64
CASTING = f"""  signoz:
    spec:
      image: signoz/signoz@{OLD}
      version: v0.150.9
  ingester:
    spec:
      image: signoz/signoz-otel-collector@{OLD}
      version: v0.150.9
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
    responses = {signoz_release.LATEST: release, f"{signoz_release.TAGS}/v0.150.10": image}
    monkeypatch.setattr(signoz_release, "read_json", responses.__getitem__)
    return release, image


def test_pins_the_manifest_list_and_leaves_the_collector_untouched(casting, upstream):
    assert signoz_release.update(casting) == ("v0.150.10", INDEX)
    updated = casting.read_text()
    assert f"image: signoz/signoz@{INDEX}\n      version: v0.150.10" in updated
    assert f"image: signoz/signoz-otel-collector@{OLD}\n      version: v0.150.9" in updated
    signoz_release.update(casting)
    assert casting.read_text() == updated


@pytest.mark.parametrize(
    "bad_release", [{"draft": True}, {"prerelease": True}, {"tag_name": "v0.150.11-rc.1"}, {"tag_name": "v0.150.8"}]
)
def test_refuses_an_unstable_release_or_downgrade(casting, upstream, bad_release):
    release, _ = upstream
    release.update(bad_release)
    with pytest.raises(ValueError, match="stable|downgrade"):
        signoz_release.update(casting)
    assert casting.read_text() == CASTING


@pytest.mark.parametrize("incomplete", [{"images": [{"os": "linux", "architecture": "amd64"}]}, {"digest": None}])
def test_requires_a_manifest_digest_for_both_linux_images(casting, upstream, incomplete):
    _, image = upstream
    image.update(incomplete)
    with pytest.raises(ValueError, match="amd64 and arm64"):
        signoz_release.update(casting)
    assert casting.read_text() == CASTING
