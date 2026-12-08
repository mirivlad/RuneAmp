export const chipModels=['auto','ay','ym'] as const;
export const chipLayouts=['ABC','ACB','BAC','BCA','CAB','CBA','Mono'] as const;
export type ChipSettings={model:typeof chipModels[number],layout:typeof chipLayouts[number],muted:boolean[]};
export function defaultChipSettings():ChipSettings{return {model:'auto',layout:'ABC',muted:Array(6).fill(false)}}
export function normalizeChipSettings(value:unknown):ChipSettings{
 const p=(value&&typeof value==='object'?value:{}) as Partial<ChipSettings>;
 return {model:chipModels.includes(p.model!)?p.model!:'auto',layout:chipLayouts.includes(p.layout!)?p.layout!:'ABC',muted:Array.from({length:6},(_,i)=>Array.isArray(p.muted)&&p.muted[i]===true)};
}
export function chipArguments(value:unknown,index:number):[number,number,number]{
 const p=normalizeChipSettings(value);return [chipModels.indexOf(p.model),chipLayouts.indexOf(p.layout),p.muted.slice(index*3,index*3+3).reduce((mask,v,i)=>mask|(v?1<<i:0),0)];
}
export function chipSide(left:number,right:number,viewport:number,width:number,visualSide?:'left'|'right'){
 const spaceLeft=left,spaceRight=viewport-right;
 if(visualSide==='right'&&spaceLeft>=width)return 'left';
 if(visualSide==='left'&&spaceRight>=width)return 'right';
 return spaceRight>=width||spaceRight>=spaceLeft?'right':'left';
}
