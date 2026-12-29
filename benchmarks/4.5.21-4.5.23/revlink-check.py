#!/usr/bin/env python3
"""Read-only 20 second RevLink sampling. No addresses, tokens or customer data."""
import os,time,pathlib,collections
P=pathlib.Path
hz=os.sysconf("SC_CLK_TCK")
def sample():
    out={}
    for p in P('/proc').glob('[0-9]*'):
        try:
            if (p/'comm').read_text().strip()!='revlink':continue
            stat=(p/'stat').read_text().split()
            io=dict(line.split(': ') for line in (p/'io').read_text().splitlines())
            group=next((x for x in (p/'cgroup').read_text().split('/') if 'revlink-' in x and '.service' in x),'-')
            group=group.split('.service')[0].split('-')[-1].strip()
            out[(int(p.name),stat[21],group)]=(int(stat[13]),int(stat[14]),int(io['syscr'])+int(io['syscw']))
        except (OSError,ValueError,KeyError,IndexError):continue
    cpu=list(map(int,P('/proc/stat').read_text().splitlines()[0].split()[1:9]))
    net=[0]*4
    for line in P('/proc/net/dev').read_text().splitlines()[2:]:
        d,data=line.split(':')
        if not (P('/sys/class/net')/d.strip()/'device').exists():continue
        fields=list(map(int,data.split()))
        for i,k in enumerate([0,8,1,9]):net[i]+=fields[k]
    sn=[l.split() for l in P('/proc/net/snmp').read_text().splitlines() if l.startswith('Tcp:')]
    tcp=dict(zip(sn[0],sn[1]))
    return time.monotonic(),out,cpu,net,[int(tcp[k]) for k in ('RetransSegs','OutSegs','ActiveOpens','PassiveOpens')]
def delta(new,old):return [a-b for a,b in zip(new,old)]
def report(a,b):
    dt=b[0]-a[0]
    c=delta(b[2],a[2]); total=max(sum(c),1)
    rx,tx,ri,ti=delta(b[3],a[3])
    re,seg,ao,po=delta(b[4],a[4])
    print('CPU busy %.1f%% sys %.1f%% softirq %.1f%% steal %.1f%%'%(100*(1-(c[3]+c[4])/total),100*c[2]/total,100*c[6]/total,100*c[7]/total))
    print('RX/TX %.1f/%.1f Mbps | packets/s %.0f/%.0f | mean bytes %.0f/%.0f | TCP opens/s %.0f | retrans/out %.2f%%'%(rx*8e-6/dt,tx*8e-6/dt,ri/dt,ti/dt,rx/max(ri,1),tx/max(ti,1),(ao+po)/dt,100*re/max(seg,1)))
    rows=[]
    for k in a[1].keys() & b[1].keys():
        u,s,ops=delta(b[1][k],a[1][k])
        rows.append(((u+s)*100/hz/dt,k[0],k[2],s*100/hz/dt,ops/dt))
    print('RevLink CPU %.1f%% (100%% per core) | stable processes %d'%(sum(r[0] for r in rows),len(rows)))
    print(' CPU%     PID         UNIT   SYS%   read/write calls/s')
    for row in sorted(rows,reverse=True): print('%5.1f %7d %12s %6.1f %10.0f'%row)
print('Sampling 20s...',flush=True)
a=sample();time.sleep(20);report(a,sample())
import json,re,subprocess
def routes(lines,pids):
    buckets={}
    for line in lines:
        try:
            event=json.loads(line)
            pid=int(event.get('_PID',0))
            if pid not in pids:continue
            msg=event.get('MESSAGE','')
            match=re.search(r'Health route=(\d+/(?:Direct|Reverse)/[A-Za-z0-9+ /:.-]+?) state=(\w+)',msg)
            if not match:continue
            vals=dict(re.findall(r'(served|failed|pending|last_rtt_ms)=([\d.]+)',msg))
            buckets.setdefault((pid,match[1]),[]).append((match[2],int(vals['served']),int(vals['failed']),int(vals['pending']),float(vals['last_rtt_ms'])))
        except (ValueError,TypeError,KeyError):continue
    print("PID   ROUTE    LAST_STATE   SERVED_DELTA FAILED_DELTA MAX_PENDING LAST_RTT_MS")
    for (pid,key),items in sorted(buckets.items()):
        if len(items)<2:continue
        start,end=items[0],items[-1]
        print(pid,key,end[0],end[1]-start[1],end[2]-start[2],max(x[3] for x in items),end[4])
try:
    proc=subprocess.run(['journalctl','--since','20 seconds ago','-u','revlink-v42-*.service','--no-pager','-o','json','-n','3000'],stdout=subprocess.PIPE,timeout=8)
    routes(proc.stdout.splitlines(),{k[0] for k in a[1].keys() & b[1].keys()})
except (OSError,subprocess.TimeoutExpired):print('journal unavailable')
