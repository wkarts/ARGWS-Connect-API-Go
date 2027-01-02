#!/usr/bin/env python3
"""Local archive-format guard tests; no Docker, root or external services."""
import importlib.util
from pathlib import Path
import io,json,os,secrets,shutil,tarfile,tempfile,unittest
from unittest.mock import patch
ROOT=Path(__file__).resolve().parents[1]
spec=importlib.util.spec_from_file_location("backup_stack",ROOT/"deploy/develop/backup-stack.py")
b=importlib.util.module_from_spec(spec);spec.loader.exec_module(b)

class BackupArchive(unittest.TestCase):
    def test_channels_identical(self):
        self.assertEqual((ROOT/"deploy/develop/backup-stack.py").read_bytes(),(ROOT/"deploy/production/backup-stack.py").read_bytes())

    def test_reject_tar_traversal_links_duplicates_and_unexpected(self):
        with tempfile.TemporaryDirectory() as td:
            p=Path(td)/"evil.tar"
            for name,typ in [("../x",tarfile.REGTYPE),("/absolute",tarfile.REGTYPE),("link",tarfile.SYMTYPE),("hard",tarfile.LNKTYPE)]:
                with tarfile.open(p,"w") as t:
                    f=tarfile.TarInfo(name);f.type=typ;f.linkname="/etc/passwd";t.addfile(f,io.BytesIO(b""))
                with self.assertRaises(b.Guard):b.tar_names(p)
            with tarfile.open(p,"w") as t:
                t.addfile(tarfile.TarInfo("duplicate"));t.addfile(tarfile.TarInfo("duplicate"))
            with self.assertRaises(b.Guard):b.tar_names(p)
            with tarfile.open(p,"w") as t:t.addfile(tarfile.TarInfo("unexpected"))
            with self.assertRaises(b.Guard):b.tar_names(p,{"expected"})

    def test_archive_tree_secret_permissions_and_manifest(self):
        with tempfile.TemporaryDirectory() as td:
            p=Path(td);src=p/"src";src.mkdir();(src/"conf").mkdir();key=src/"conf/token.key";key.write_bytes(b"synthetic");key.chmod(0o600)
            tar=p/"data.tar";b.archive_tree(src,tar)
            dest=p/"restored";dest.mkdir();b.extract_tree(tar,dest)
            self.assertEqual((dest/"conf/token.key").read_bytes(),b"synthetic")
            self.assertEqual((dest/"conf/token.key").stat().st_mode&0o777,0o600)
            (src/"unsafe").symlink_to(key)
            with self.assertRaises(b.Guard):b.archive_tree(src,p/"bad.tar")

    @unittest.skipUnless(shutil.which("gpg"),"GPG unavailable")
    def test_encryption_wrong_password_and_tamper(self):
        with tempfile.TemporaryDirectory() as td:
            p=Path(td);raw=p/"raw";raw.write_bytes(b"fixture-only "+os.urandom(1024))
            enc=p/"encrypted";passphrase=b"fixture 32-byte password 12345678\n"
            b.gpg("encrypt",raw,enc,passphrase);b.gpg("decrypt",enc,p/"out",passphrase)
            self.assertEqual(raw.read_bytes(),(p/"out").read_bytes())
            self.assertNotIn(b"fixture-only",enc.read_bytes())
            with self.assertRaises(b.Guard):b.gpg("decrypt",enc,p/"wrong",b"wrong password fixture 123456\n")
            corrupt=p/"corrupt";data=bytearray(enc.read_bytes());data[len(data)//2]^=1;corrupt.write_bytes(data)
            with self.assertRaises(b.Guard):b.gpg("decrypt",corrupt,p/"bad",passphrase)

    @unittest.skipUnless(shutil.which("docker"),"Compose unavailable")
    def test_restore_compose_real_render_no_ports_or_default_network(self):
        with tempfile.TemporaryDirectory() as td:
            p=Path(td);src=p/"source";src.mkdir();dst=p/"target";dst.mkdir()
            template=ROOT/"deploy/develop/compose.yaml"
            keys=("AUTHENTICATION_API_KEY","POSTGRES_PASSWORD","RABBITMQ_PASSWORD","MINIO_ROOT_PASSWORD","MINIO_APP_PASSWORD")
            lines=(ROOT/"deploy/develop/.env.example").read_text().splitlines()
            env="\n".join([k+"="+secrets.token_hex(32) for k in keys]+[x for x in lines if not any(x.startswith(k+"=") for k in keys)])+"\n"
            for d in (src,dst):
                shutil.copyfile(template,d/"compose.yaml");(d/".env").write_text(env)
            old=b.config(src,"source");trusted=b.config(dst,"target")
            self.assertEqual(b.normalized_config(json.loads(json.dumps(old))),b.normalized_config(json.loads(json.dumps(trusted))))
            c=b.isolated_config(trusted)
            (dst/".env").write_text("COMPOSE_PROFILES=postgres,rabbitmq,minio\n")
            (dst/"compose.yaml").write_text(json.dumps(c,indent=2,ensure_ascii=True)+"\n")
            cfg=b.config(dst,"target",isolated=True)
            self.assertFalse(cfg["services"]["connect-api"].get("ports"))
            self.assertEqual(set(cfg["services"]["connect-api"]["networks"]),{"infra"})
            self.assertEqual(cfg["services"]["connect-api"]["environment"]["AUTO_CONNECT"],"false")
            self.assertEqual(cfg["services"]["minio-init"]["command"],c["services"]["minio-init"]["command"])

    def test_broker_pending_external_messages_fail_closed(self):
        root=Path("/synthetic")
        wake="connect-api-go.media.wake.v1."+"a"*32
        with patch.object(b,"compose",return_value=json.dumps([{"name":wake,"messages_ready":1,"messages_unacknowledged":0}]).encode()):
            b.require_drained_broker(root,"fixture")
        with patch.object(b,"compose",return_value=json.dumps([{"name":"external-events","messages_ready":0,"messages_unacknowledged":1}]).encode()):
            with self.assertRaises(b.Guard):b.require_drained_broker(root,"fixture")

    def test_existing_target_rejected_before_docker(self):
        with tempfile.TemporaryDirectory() as td:
            p=Path(td)
            with self.assertRaises(b.Guard):b.restore(p,p,"other",{"source_project":"source"})
            self.assertTrue(p.is_dir())

if __name__=="__main__":unittest.main(verbosity=2)

