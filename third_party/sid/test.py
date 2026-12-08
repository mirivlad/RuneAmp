"""Generate two independent C64 tones; test actual libsidplayfp PCM, no music/ROMs."""
import math, struct, subprocess, sys
def fixture():
    h=bytearray(124)
    h[:4]=b'PSID'
    struct.pack_into('>HHHHHHH',h,4,2,124,0x1000,0x1000,0x1040,2,1)
    h[22:31]=b'Test tone'
    h[54:61]=b'RuneAmp'
    # Init receives zero-based song number in A. Shift the frequency high byte.
    # Set SID frequency, pulse width, attack/decay, sustain/release, triangle and volume.
    code=bytearray([0x0a,0x0a,0x0a,0x18,0x69,0x10,0x8d,0x01,0xd4])
    for value,addr in [(0,0xd400),(0,0xd402),(8,0xd403),(0x00,0xd405),(0xf0,0xd406),(0x11,0xd404),(0x0f,0xd418)]:
        code.extend([0xa9,value,0x8d,addr&255,addr>>8])
    code.append(0x60)
    code.extend([0xea]*(64-len(code)))
    code.append(0x60)
    return bytes(h+code)
if __name__=='__main__':
    renderer=sys.argv[1] if len(sys.argv)>1 else 'runeamp-sid'
    if len(sys.argv)>2:
        open(sys.argv[2],'wb').write(fixture())
        sys.exit(0)
    outputs=[]
    for song in [1,2]:
        data=subprocess.check_output([renderer,str(song),'2'],input=fixture(),timeout=30)
        assert len(data)==44100*2*2*2,len(data)
        pcm=struct.unpack('<%dh'%(len(data)//2),data)
        rms=math.sqrt(sum((x/32768)**2 for x in pcm)/len(pcm))
        assert rms>0.001,rms
        outputs.append(data)
        print('PASS SID song',song,'PCM RMS',rms)
    assert outputs[0]!=outputs[1]
    assert subprocess.run([renderer,'3','1'],input=fixture(),stdout=subprocess.DEVNULL).returncode!=0
    assert subprocess.run([renderer,'1','1'],input=b'invalid',stdout=subprocess.DEVNULL).returncode!=0
