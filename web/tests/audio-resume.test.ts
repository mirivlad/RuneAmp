import {test} from 'node:test';
import assert from 'node:assert/strict';
import {resumeAudio} from '../src/audio-resume.ts';
test('already running context is not resumed',async()=>{await resumeAudio({state:'running',resume:()=>{throw Error('unexpected')}})});
test('successful resume and rejection',async()=>{const c:{state:AudioContextState;resume:()=>Promise<void>}={state:'suspended',resume:async()=>{c.state='running'}};await resumeAudio(c);await assert.rejects(resumeAudio({state:'suspended',resume:async()=>{throw Error('blocked')}}),/blocked/)});
test('hanging browser returns control after timeout',async()=>{await assert.rejects(resumeAudio({state:'suspended',resume:()=>new Promise(()=>{})},10),/Не удалось запустить звук/)});
