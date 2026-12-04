"""Real libpq connection regression using only a disposable, network-isolated database."""
import argparse
import os
from pathlib import Path
import subprocess
import sys
import time
from urllib.parse import quote

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / 'scripts'))
from postgres_connection import connection_env

parser = argparse.ArgumentParser()
parser.add_argument('--image', choices=('postgres:16', 'postgres:18'), default='postgres:18')
args = parser.parse_args()
container = subprocess.check_output(['docker','run','--detach','--rm','--network','none','--read-only','--cap-drop','ALL','--user','65534:65534','--tmpfs','/scratch:rw,nosuid,nodev,mode=1777','--entrypoint','/bin/sh',args.image,'-ec', 'mkdir /scratch/data /scratch/socket; initdb -D /scratch/data -U fixture_user --auth=trust >/scratch/init.log; exec postgres -D /scratch/data -k /scratch/socket -p 55432 -c listen_addresses='], text=True).strip()
try:
    connection = connection_env('postgresql://fixture_user:fixture%3Apassword@' + quote('/scratch/socket',safe='') + ':55432/kairo_fixture?sslmode=require')
    env = {key:value for key,value in os.environ.items() if not key.startswith('PG')}
    env.update(connection)
    command = ['docker','exec']
    for key in connection: command.extend(['--env',key])
    command.append(container)
    for _ in range(80):
        result=subprocess.run(command+['pg_isready'], env=env, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        if result.returncode==0:break
        time.sleep(.1)
    else:raise RuntimeError('Fixture database did not start')
    subprocess.run(command+['createdb','--maintenance-db=postgres','kairo_fixture'],env=env,check=True,stdout=subprocess.DEVNULL)
    result=subprocess.check_output(command+['psql','-X','-tAc','select current_database(), current_user'],env=env,text=True).strip()
    assert result=='kairo_fixture|fixture_user',result
    dump=subprocess.check_output(command+['pg_dump','--format=custom','--no-owner','--no-acl'],env=env)
    assert dump.startswith(b'PGDMP')
    print('PASS',args.image,'psql and pg_dump connect using split libpq environment')
finally:
    subprocess.run(['docker','rm','--force',container],stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL)
