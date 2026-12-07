export type SelectionModifiers={shiftKey?:boolean;ctrlKey?:boolean;metaKey?:boolean};
export class MultiSelection {
 readonly ids=new Set<string>();
 anchor='';
 clear(){this.ids.clear();this.anchor=''}
 all(keys:readonly string[]){this.clear();for(const key of keys)this.ids.add(key)}
 click(key:string,keys:readonly string[],m:SelectionModifiers={},checked?:boolean){
  const extend=!!(m.ctrlKey||m.metaKey),start=keys.indexOf(this.anchor),end=keys.indexOf(key);
  if(m.shiftKey&&start>=0&&end>=0){
   if(!extend&&checked===undefined)this.ids.clear();
   for(let i=Math.min(start,end);i<=Math.max(start,end);i++)checked===false?this.ids.delete(keys[i]):this.ids.add(keys[i]);
   return;
  }
  if(checked!==undefined){checked?this.ids.add(key):this.ids.delete(key)}
  else if(extend){this.ids.has(key)?this.ids.delete(key):this.ids.add(key)}
  else {this.ids.clear();this.ids.add(key)}
  this.anchor=key;
 }
}
