// Expose the two additional bindings in the npm-compiled player.js.
// The corresponding TypeScript changes are in inspect-patch.py.
export function sidInspectorPlayer(source){
 const anchor='    getSidStatus(sidNum) {';
 if(source.split(anchor).length!==2)throw Error('Unexpected SID player API');
 return source.replace(anchor,`    runeSetInspect(enabled) { this.context?.runeSetInspect(enabled); }
    runeGetScope(sidNum) { return this.context?.runeGetScope(sidNum) ?? null; }
`+anchor);
}
