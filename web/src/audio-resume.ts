// A browser may leave resume() pending indefinitely when audio is unavailable.
export async function resumeAudio(context:Pick<AudioContext,'state'|'resume'>,timeout=5000):Promise<void>{
 if(context.state==='running')return;
 let timer:ReturnType<typeof setTimeout>|undefined;
 try{
  await Promise.race([context.resume(),new Promise<never>((_,reject)=>{timer=setTimeout(()=>reject(new Error('Не удалось запустить звук. Проверьте устройство вывода и разрешение воспроизведения, затем нажмите Play.')),timeout)})]);
 }finally{if(timer!==undefined)clearTimeout(timer)}
 if(String(context.state)!=='running')throw Error('Аудиоустройство недоступно. Проверьте настройки звука и нажмите Play.');
}
