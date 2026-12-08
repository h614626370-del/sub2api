import argparse
import hashlib
import importlib.util
import io
import json
import os
from pathlib import Path
import shutil
import subprocess
import tarfile
import tempfile
import unittest
from unittest.mock import patch

import yaml

ROOT = Path(__file__).resolve().parents[2]
spec = importlib.util.spec_from_file_location('release_matrix', Path(__file__).with_name('release_matrix.py'))
release = importlib.util.module_from_spec(spec)
spec.loader.exec_module(release)


class ReleaseMatrixTest(unittest.TestCase):
    def test_release_versions_support_custom_revision(self):
        for version in ('2.9.7', '2.9.8-rc.1', '2.9.7.1', '2.9.7.10-rc.1'):
            self.assertEqual(release.archive_name(version, {'goos': 'linux', 'goarch': 'amd64'}),
                             f'sub2api_{version}_linux_amd64.tar.gz')
        for version in ('2.9.7.1.2', '2.9.7.x', '../2.9.7.1', '2.9.7.1/path'):
            with self.subTest(version=version), self.assertRaises(ValueError):
                release.archive_name(version, {'goos': 'linux', 'goarch': 'amd64'})

    def test_reauth_runtime_supports_custom_revision(self):
        script = (ROOT / 'tools/reauth-runtime/build.sh').read_text()
        validation, marker, _ = script.partition('runtime_output=$(mktemp -d)')
        self.assertTrue(marker)
        for version, expected in (('2.9.7', 0), ('2.9.8-rc.1', 0), ('2.9.7.1', 0), ('2.9.7.10-rc.1', 0), ('2.9.7.1.2', 1), ('../2.9.7.1', 1)):
            with self.subTest(version=version):
                result = subprocess.run(['bash', '-c', 'VERSION=$1\nARCH=amd64\n' + validation,
                                         'validate-runtime-release', version], capture_output=True, text=True)
                self.assertEqual(result.returncode, expected, result.stderr)

    def setUp(self):
        self.previous = Path.cwd()
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        os.chdir(self.temp.name)
        self.addCleanup(os.chdir, self.previous)
        for name in ('.goreleaser.yaml', '.goreleaser.simple.yaml'):
            shutil.copyfile(ROOT / name, name)
        Path('backend/cmd/server').mkdir(parents=True)
        release.VERSION_FILE.write_text('9.8.7\n')

    def fixture_artifacts(self, simple=False, version='9.8.7'):
        directory = Path('release-input')
        directory.mkdir()
        for target in release.targets(simple):
            name = release.archive_name(version, target)
            archive = directory / name
            with tarfile.open(archive, 'w:gz') as out:
                info = tarfile.TarInfo('sub2api')
                info.size = 7
                info.mode = 0o755
                out.addfile(info, io.BytesIO(b'fixture'))
            metadata = {'version': version, 'sha': 'a' * 40, 'target': target,
                        'archive': name, 'sha256': release.sha256(archive)}
            (directory / f"manifest-{target['goos']}-{target['goarch']}.json").write_text(json.dumps(metadata))
        return argparse.Namespace(input='release-input', version=version, sha='a' * 40, simple=simple, output='contexts')

    def test_four_part_release_plan_and_artifacts(self):
        release.VERSION_FILE.write_text('9.8.7.10\n')
        with patch.dict(os.environ, {'GITHUB_OUTPUT': 'outputs'}), patch.object(subprocess, 'check_output', return_value='a' * 40 + '\n'):
            release.plan(argparse.Namespace(ref='v9.8.7.10', dry_run=False, simple=False, allow_version_mismatch=False))
        output = dict(line.split('=', 1) for line in Path('outputs').read_text().splitlines())
        self.assertEqual(output['version'], '9.8.7.10')
        self.assertEqual(output['tag'], 'v9.8.7.10')
        self.assertEqual(output['prerelease'], 'false')
        self.assertEqual(release.VERSION_FILE.read_text(), '9.8.7.10\n')
        release.verify(self.fixture_artifacts(version='9.8.7.10'))

    def test_full_and_simple_matrix_only_build_linux_amd64(self):
        expected = [{'goos': 'linux', 'goarch': 'amd64'}]
        for simple in (False, True):
            self.assertEqual(release.config(simple)['builds'][0]['goos'], ['linux'])
            self.assertEqual(release.targets(simple), expected)

    def test_older_release_config_cannot_select_non_linux_targets(self):
        old_config = release.config()
        old_config['builds'][0]['goos'].extend(['windows', 'darwin'])
        release.FULL_CONFIG.write_text(yaml.safe_dump(old_config))
        self.assertEqual(release.targets(), [{'goos': 'linux', 'goarch': 'amd64'}])
        for goos in ('windows', 'darwin'):
            with self.subTest(goos=goos), self.assertRaisesRegex(ValueError, 'unsupported build target'):
                release.generate_config(argparse.Namespace(mode='build', simple=False, goos=goos,
                                                           goarch='amd64', output='leaf.yaml'))

    def test_runtime_and_image_release_targets_are_amd64_only(self):
        for filename, job in (('release.yml', 'build-reauth-runtime'), ('reauth-runtime.yml', 'package')):
            workflow = yaml.safe_load((ROOT / '.github/workflows' / filename).read_text())
            self.assertEqual(workflow['jobs'][job]['strategy']['matrix']['include'],
                             [{'arch': 'amd64', 'runner': 'ubuntu-24.04'}])
        for simple in (False, True):
            config = release.config(simple)
            for docker in config['dockers']:
                self.assertEqual(docker['goarch'], 'amd64')
            for manifest in config.get('docker_manifests', []):
                self.assertTrue(all(image.endswith('-amd64') for image in manifest['image_templates']))
        validation = (ROOT / 'tools/reauth-runtime/build.sh').read_text().split('runtime_output=$(mktemp -d)')[0]
        result = subprocess.run(['bash', '-c', 'VERSION=9.8.7\nARCH=arm64\n' + validation],
                                capture_output=True, text=True)
        self.assertNotEqual(result.returncode, 0)

    def test_leaf_keeps_packaging_and_selects_only_one_target(self):
        original = release.config()
        release.generate_config(argparse.Namespace(mode='build', simple=False, goos='linux', goarch='amd64', output='leaf.yaml'))
        leaf = yaml.safe_load(Path('leaf.yaml').read_text())
        self.assertEqual(leaf['builds'][0]['goos'], ['linux'])
        self.assertEqual(leaf['builds'][0]['goarch'], ['amd64'])
        self.assertEqual(leaf['builds'][0]['ignore'], [])
        self.assertEqual(leaf['archives'], original['archives'])
        self.assertEqual(leaf['release'], original['release'])
        self.assertFalse(leaf['dockers'])
        self.assertIn('{{ .Env.RELEASE_DATE }}', '\n'.join(leaf['builds'][0]['ldflags']))

    def test_publication_config_has_no_compilation_or_docker_work(self):
        for simple in (False, True):
            with self.subTest(simple=simple):
                original = release.config(simple)
                release.generate_config(argparse.Namespace(mode='publish', simple=simple, output='publisher.yaml'))
                data = yaml.safe_load(Path('publisher.yaml').read_text())
                self.assertTrue(data['builds'][0]['skip'])
                self.assertFalse(data['archives'])
                self.assertFalse(data['dockers'])
                self.assertEqual(data['release']['header'], original['release']['header'])
                self.assertEqual(data['release']['footer'], original['release']['footer'])
                if simple:
                    self.assertTrue(data['checksum']['disable'])
                    self.assertTrue(data['release']['skip_upload'])
                else:
                    self.assertEqual(data['checksum']['extra_files'], data['release']['extra_files'])
                    self.assertEqual(data['release']['extra_files'], [{'glob': 'release-input/sub2api_*_linux_*.tar.gz'}])

    def test_collect_and_verify_hash_and_source_binding(self):
        args = self.fixture_artifacts()
        release.verify(args)
        file = next(Path(args.input).glob('*.tar.gz'))
        file.write_bytes(b'corrupted')
        with self.assertRaisesRegex(ValueError, 'checksum mismatch'):
            release.verify(args)

    def test_missing_extra_and_wrong_commit_artifacts_are_rejected(self):
        args = self.fixture_artifacts(True)
        args.sha = 'b' * 40
        with self.assertRaises(ValueError):
            release.verify(args)
        args.sha = 'a' * 40
        Path('release-input/unexpected').write_text('not an asset')
        with self.assertRaises(ValueError):
            release.verify(args)
        Path('release-input/unexpected').unlink()
        next(Path('release-input').glob('*.tar.gz')).unlink()
        with self.assertRaises(FileNotFoundError):
            release.verify(args)

    def test_linux_context_preserves_binary_executable_mode(self):
        args = self.fixture_artifacts()
        Path('Dockerfile.goreleaser').write_text('FROM scratch\nCOPY sub2api /sub2api\n')
        Path('deploy').mkdir()
        Path('deploy/docker-entrypoint.sh').write_text('#!/bin/sh\nexec /app/sub2api\n')
        Path('backend/resources').mkdir()
        Path('backend/resources/data').write_text('fixture')
        Path('THIRD_PARTY_NOTICES.md').write_text('BEpusdt collection engine notices\n')
        Path('LICENSES').mkdir()
        Path('LICENSES/BEpusdt-GPL-3.0.txt').write_text('BEpusdt GPL-3.0 license fixture\n')
        release.contexts(args)
        self.assertEqual({path.name for path in Path('contexts').iterdir()}, {'amd64'})
        for arch in ('amd64',):
            binary = Path('contexts') / arch / 'sub2api'
            self.assertEqual(binary.read_bytes(), b'fixture')
            self.assertEqual(binary.stat().st_mode & 0o777, 0o755)
            context = binary.parent
            self.assertEqual((context / 'THIRD_PARTY_NOTICES.md').read_text(), Path('THIRD_PARTY_NOTICES.md').read_text())
            self.assertEqual((context / 'LICENSES/BEpusdt-GPL-3.0.txt').read_text(), Path('LICENSES/BEpusdt-GPL-3.0.txt').read_text())

    def test_tag_push_requires_committed_version_to_match_tag(self):
        release.VERSION_FILE.write_text('9.8.6\n')
        args = argparse.Namespace(ref='v9.8.7', dry_run=False, simple=False, allow_version_mismatch=False)
        with patch.object(subprocess, 'check_output', return_value='a' * 40 + '\n'):
            with self.assertRaisesRegex(ValueError, "is '9.8.6', expected '9.8.7'"):
                release.plan(args)

    def test_manual_release_of_older_tag_warns_and_uses_tag_version(self):
        release.VERSION_FILE.write_text('9.8.6\n')
        args = argparse.Namespace(ref='v9.8.7', dry_run=False, simple=False, allow_version_mismatch=True)
        with patch.dict(os.environ, {'GITHUB_OUTPUT': 'outputs'}), patch.object(subprocess, 'check_output', return_value='a' * 40 + '\n'):
            release.plan(args)
        output = dict(line.split('=', 1) for line in Path('outputs').read_text().splitlines())
        self.assertEqual(output['version'], '9.8.7')
        self.assertEqual(release.VERSION_FILE.read_text(), '9.8.7\n')

    def test_plan_requires_a_tag_for_publication(self):
        args = argparse.Namespace(ref='main', dry_run=False, simple=False, allow_version_mismatch=False)
        with patch.object(subprocess, 'check_output', return_value='a' * 40 + '\n'):
            with self.assertRaisesRegex(ValueError, 'version tag'):
                release.plan(args)
        args.ref = 'v9.8.7'
        with patch.object(subprocess, 'check_output', side_effect=['a' * 40 + '\n', 'b' * 40 + '\n']):
            with self.assertRaisesRegex(ValueError, 'does not match'):
                release.plan(args)

    def test_dry_run_plan_resolves_matrix_without_a_new_tag(self):
        with patch.dict(os.environ, {'GITHUB_OUTPUT': 'outputs', 'GITHUB_REPOSITORY_OWNER': 'ExampleOwner'}), patch.object(subprocess, 'check_output', return_value='a' * 40 + '\n'):
            release.plan(argparse.Namespace(ref='feature/matrix', dry_run=True, simple=False))
        output = dict(line.split('=', 1) for line in Path('outputs').read_text().splitlines())
        self.assertEqual(output['dry_run'], 'true')
        self.assertEqual(output['owner_lower'], 'exampleowner')
        self.assertEqual(json.loads(output['matrix'])['include'], release.targets())

    def test_docker_commands_do_not_publish_during_dry_run(self):
        fake_bin = Path('bin')
        fake_bin.mkdir()
        docker = fake_bin / 'docker'
        docker.write_text('#!/bin/sh\nprintf "%s\\n" "$*" >> "$DOCKER_LOG"\n')
        docker.chmod(0o755)
        env = {**os.environ, 'PATH': str(fake_bin.resolve()) + os.pathsep + os.environ['PATH'],
               'DOCKER_LOG': str(Path('docker.log').resolve()), 'RUNNER_TEMP': self.temp.name,
               'RELEASE_VERSION': '9.8.7', 'RELEASE_SHA': 'a' * 40, 'GITHUB_REPOSITORY': 'ExampleOwner/sub2api',
               'DRY_RUN': 'true', 'SIMPLE_RELEASE': 'false', 'DOCKERHUB_USERNAME': 'skip'}
        subprocess.run(['bash', str(ROOT / '.github/release-tools/release-images.sh')], env=env, check=True)
        log = Path('docker.log').read_text()
        self.assertEqual(log.count('buildx build'), 1)
        self.assertIn('linux/amd64', log)
        self.assertNotIn('arm64', log)
        self.assertNotIn('--push', log)
        self.assertNotIn('imagetools', log)
        self.assertNotIn('skip/sub2api', log)
        self.assertIn('ghcr.io/exampleowner/sub2api', log)


    def test_published_full_and_simple_image_tags(self):
        fake_bin = Path('bin')
        fake_bin.mkdir()
        docker = fake_bin / 'docker'
        docker.write_text('#!/bin/sh\nprintf "%s\\n" "$*" >> "$DOCKER_LOG"\n')
        docker.chmod(0o755)
        for simple in (False, True):
            with self.subTest(simple=simple):
                log_path = Path(f'docker-{simple}.log').resolve()
                env = {**os.environ, 'PATH': str(fake_bin.resolve()) + os.pathsep + os.environ['PATH'],
                       'DOCKER_LOG': str(log_path), 'RUNNER_TEMP': self.temp.name,
                       'RELEASE_VERSION': '9.8.7.10', 'RELEASE_SHA': 'a' * 40, 'GITHUB_REPOSITORY': 'ExampleOwner/sub2api',
                       'DRY_RUN': 'false', 'SIMPLE_RELEASE': str(simple).lower(), 'DOCKERHUB_USERNAME': 'fixturehub'}
                subprocess.run(['bash', str(ROOT / '.github/release-tools/release-images.sh')], env=env, check=True)
                log = log_path.read_text()
                self.assertIn('--push', log)
                self.assertIn('ghcr.io/exampleowner/sub2api:9.8.7.10', log)
                self.assertEqual(log.count('buildx build'), 1)
                self.assertNotIn('arm64', log)
                if simple:
                    self.assertNotIn('fixturehub', log)
                    self.assertNotIn('imagetools', log)
                    self.assertIn('ghcr.io/exampleowner/sub2api:latest', log)
                else:
                    self.assertEqual(log.count('imagetools create'), 2)
                    self.assertIn('fixturehub/sub2api:9.8', log)
                    self.assertIn('ghcr.io/exampleowner/sub2api:9', log)



    def test_prerelease_plan_and_image_tags_are_isolated(self):
        release.VERSION_FILE.write_text('9.8.7-rc.1\n')
        with patch.dict(os.environ, {'GITHUB_OUTPUT': 'outputs'}), patch.object(subprocess, 'check_output', return_value='a' * 40 + '\n'):
            release.plan(argparse.Namespace(ref='feature/rc', dry_run=True, simple=False))
        output = dict(line.split('=', 1) for line in Path('outputs').read_text().splitlines())
        self.assertEqual(output['prerelease'], 'true')
        fake_bin = Path('bin')
        fake_bin.mkdir()
        docker = fake_bin / 'docker'
        docker.write_text('#!/bin/sh\nprintf "%s\\n" "$*" >> "$DOCKER_LOG"\n')
        docker.chmod(0o755)
        for simple in (False, True):
            with self.subTest(simple=simple):
                log_path = Path(f'rc-{simple}.log').resolve()
                env = {**os.environ, 'PATH': str(fake_bin.resolve()) + os.pathsep + os.environ['PATH'],
                       'DOCKER_LOG': str(log_path), 'RUNNER_TEMP': self.temp.name,
                       'RELEASE_VERSION': '9.8.7-rc.1', 'RELEASE_SHA': 'a' * 40, 'GITHUB_REPOSITORY': 'ExampleOwner/sub2api',
                       'DRY_RUN': 'false', 'SIMPLE_RELEASE': str(simple).lower(), 'DOCKERHUB_USERNAME': 'fixturehub'}
                subprocess.run(['bash', str(ROOT / '.github/release-tools/release-images.sh')], env=env, check=True)
                log = log_path.read_text()
                self.assertIn('--push', log)
                self.assertIn(':9.8.7-rc.1', log)
                self.assertNotIn(':latest', log)
                self.assertNotRegex(log, r':9(?:\.8)?(?:\s|$)')
        workflow = yaml.safe_load((ROOT / '.github/workflows/release.yml').read_text())
        # Both stable and prerelease tags must already contain VERSION; no
        # post-release writer may mutate the default branch.
        self.assertNotIn("sync-version-file", workflow["jobs"])
        notification = next(step for step in workflow['jobs']['release']['steps'] if step.get('name') == 'Send Telegram Notification')
        self.assertIn("prerelease != 'true'", notification['if'])

    def test_release_announcement_requires_explicit_opt_in(self):
        workflow = yaml.safe_load((ROOT / '.github/workflows/release.yml').read_text())
        trigger = workflow.get('on', workflow.get(True))
        self.assertIs(trigger['workflow_dispatch']['inputs']['notify_release']['default'], False)
        step = next(step for step in workflow['jobs']['release']['steps'] if step.get('name') == 'Send Telegram Notification')
        self.assertIn('inputs.notify_release == true', step['if'])


if __name__ == '__main__':
    unittest.main()
