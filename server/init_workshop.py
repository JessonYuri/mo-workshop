"""Initialize a private workshop from a clean local game installation."""
import argparse
import json
from pathlib import Path
import secrets
import shutil
import ssl
import subprocess
import tempfile
from urllib.parse import urlsplit
import uuid

from seed import seed
from workshop import Workshop


def initialize(args):
    server = urlsplit(args.server)
    if (server.scheme != 'https' or not server.hostname or server.username is not None
            or server.path or server.query or server.fragment):
        raise ValueError('服务器地址应类似 https://mo.example.com:23457')
    ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER).load_cert_chain(args.certificate, args.key)

    with tempfile.TemporaryDirectory() as temporary:
        baseline = Path(temporary) / 'baseline'
        seed(args.game, baseline)
        args.state.mkdir(mode=0o700, parents=True, exist_ok=False)
        subprocess.run(['git', 'clone', '--quiet', '--bare', str(baseline),
                        str(args.state / 'game.git')], check=True)

    shutil.copyfile(args.certificate, args.state / 'tls.crt')
    shutil.copyfile(args.key, args.state / 'tls.key').chmod(0o600)
    if args.implicit_rules:
        shutil.copyfile(args.implicit_rules, args.state / 'implicit-rules.ini')

    token = secrets.token_urlsafe(48)
    (args.state / 'keys.json').write_text(json.dumps({'player': token}))
    workshop = Workshop(args.state)
    workshop.init_catalog()
    workshop.manifest(workshop.rev('master'))
    workshop.mutate('tag', {'name': '原版底版', 'author': '管理员',
                            'request': uuid.uuid4().hex, 'selection': []})

    player = args.state / 'player'
    player.mkdir(mode=0o700)
    config = {
        'Server': args.server,
        'Certificate': args.certificate.read_text(),
        'Token': token,
    }
    (player / 'connection.json').write_text(json.dumps(config, indent=2) + '\n')
    print(f'已初始化。群客户端配置位于 {player / "connection.json"}')


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('game', type=lambda p: Path(p).resolve())
    parser.add_argument('state', type=lambda p: Path(p).resolve())
    parser.add_argument('--server', required=True)
    parser.add_argument('--certificate', required=True, type=Path)
    parser.add_argument('--key', required=True, type=Path)
    parser.add_argument('--implicit-rules', type=Path)
    initialize(parser.parse_args())
