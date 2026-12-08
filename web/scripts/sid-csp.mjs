// Adapt the generated Embind glue from libsidplayfp-wasm 1.1.1 to a CSP
// that permits WebAssembly but prohibits generated JavaScript. Preserve the
// wire conversions and destructor ordering of the original generated invokers.
// Fail the build rather than silently patch a different upstream implementation.
import {createHash} from 'node:crypto';
export function sidCSP(source){
 if(createHash("sha256").update(source).digest("hex")!=="4b85083243210ff09bfaeaffe850e77c3822bcc4011eb5aa5932094377ad7c83")throw Error("Unexpected SID glue SHA256");
 const replace=(start,end,body)=>{
  const i=source.indexOf(start),j=source.indexOf(end,i+start.length);
  if(i<0||j<0||source.indexOf(start,i+1)>=0)throw Error('Unexpected SID Embind glue: '+start);
  source=source.slice(0,i)+body+source.slice(j);
 };
 replace('function craftInvokerFunction(', 'var __embind_register_class_constructor=', `function craftInvokerFunction(humanName,argTypes,classType,cppInvokerFunc,cppTargetFunc,isAsync){
 if(argTypes.length<2)throwBindingError("argTypes array size mismatch");
 var method=argTypes[1]!==null&&classType!==null,stack=usesDestructorStack(argTypes),returns=argTypes[0].name!=="void";
 return createNamedFunction(humanName,function(...args){
  var destructors=stack?[]:null,wired=[],start=method?1:2;
  for(var i=start;i<argTypes.length;i++){
   wired.push(argTypes[i].toWireType(destructors,i===1?this:args[i-2]));
  }
  var rv=cppInvokerFunc(cppTargetFunc,...wired);
  if(stack){runDestructors(destructors)}else{
   for(var i=start;i<argTypes.length;i++){
    if(argTypes[i].destructorFunction!==null)argTypes[i].destructorFunction(wired[i-start]);
   }
  }
  if(returns)return argTypes[0].fromWireType(rv);
 });
}`);
 replace('var __emval_get_method_caller=', 'var __emval_get_property=', `var __emval_get_method_caller=(argCount,argTypes,kind)=>{
 var types=emval_lookupTypes(argCount,argTypes),retType=types.shift();
 var invokerFunction=(obj,func,destructorsRef,args)=>{
  var values=[],offset=0;
  for(var t of types){values.push(t.readValueFromPointer(args+offset));offset+=t.argPackAdvance}
  var rv=kind===1?Reflect.construct(func,values):Reflect.apply(func,obj,values);
  if(!retType.isVoid)return emval_returnValue(retType,destructorsRef,rv);
 };
 return emval_addMethodCaller(createNamedFunction("methodCaller",invokerFunction));
};`);
 replace('var emval_get_global=', 'var __emval_get_global=', 'var emval_get_global=()=>globalThis;');
 if(/newFunc\(Function,|\b(?:new\s+Function|Function\(|eval\()/.test(source))throw Error('Unexpected dynamic JavaScript in SID glue');
 return source;
}
