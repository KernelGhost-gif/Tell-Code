package tell

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

type XRayDocument struct {
	Version int `json:"v"`
	Imports []XRayImport `json:"imports"`
}
type XRayImport struct {
	Alias string `json:"alias"`
	Library string `json:"library"`
	Module string `json:"module"`
	RuntimeStatus string `json:"runtime_status"`
	SourcePath string `json:"source_path,omitempty"`
	Exports []XRayFunction `json:"exports"`
	UsedFunctions []string `json:"used_functions,omitempty"`
	Error string `json:"error,omitempty"`
}
type XRayFunction struct {
	Name string `json:"name"`
	Parameters []XRayParameter `json:"parameters"`
	ReturnType string `json:"return_type"`
	ReturnConfidence string `json:"return_confidence"`
	Confidence string `json:"confidence"`
	Docstring string `json:"docstring,omitempty"`
	Used bool `json:"used,omitempty"`
}
type XRayParameter struct {
	Name string `json:"name"`
	Type string `json:"type"`
	Confidence string `json:"confidence"`
	Default string `json:"default,omitempty"`
	HasDefault bool `json:"has_default,omitempty"`
	Optional bool `json:"optional,omitempty"`
}
type xrayMetadata struct {
	SourcePath string `json:"source_path"`
	Functions []XRayFunction `json:"functions"`
	Error string `json:"error"`
	SourceText string `json:"source_text"`
	TypesText string `json:"types_text"`
	TypesPath string `json:"types_path"`
}

type xrayCacheEntry struct {
	metadata xrayMetadata
	sourceMtime int64
	typesMtime int64
}
var xrayCache = struct {
	sync.RWMutex
	entries map[string]xrayCacheEntry
}{entries: make(map[string]xrayCacheEntry)}
var (
	xrayPythonImportRE = regexp.MustCompile(`(?i)^use[[:space:]]+the[[:space:]]+python[[:space:]]+library[[:space:]]+called[[:space:]]+(.+)$`)
	xrayJSImportRE = regexp.MustCompile(`(?i)^use[[:space:]]+the[[:space:]]+javascript[[:space:]]+library[[:space:]]+called[[:space:]]+(.+)$`)
	xrayCallRE = regexp.MustCompile(`([A-Za-z_][A-Za-z0-9_]*)[.]([A-Za-z_$][A-Za-z0-9_$]*)[[:space:]]*[(]`)
	jsFunctionRE = regexp.MustCompile(`(?s)(/\*\*.*?\*/[[:space:]]*)?(export[[:space:]]+)?(declare[[:space:]]+)?(async[[:space:]]+)?function[[:space:]]+([A-Za-z_$][A-Za-z0-9_$]*)[[:space:]]*[(]([^)]*)[)][[:space:]]*(:[[:space:]]*[^{};]+)?`)
	jsVariableFunctionRE = regexp.MustCompile(`(?s)(/\*\*.*?\*/[[:space:]]*)?(export[[:space:]]+)?(declare[[:space:]]+)?(const|let|var)[[:space:]]+([A-Za-z_$][A-Za-z0-9_$]*)[[:space:]]*:[[:space:]]*[(]([^)]*)[)][[:space:]]*=>[[:space:]]*([^;\n]+)`)
	jsSourceArrowRE = regexp.MustCompile(`(?s)(/\*\*.*?\*/[[:space:]]*)?(export[[:space:]]+)?(const|let|var)[[:space:]]+([A-Za-z_$][A-Za-z0-9_$]*)[[:space:]]*=[[:space:]]*(async[[:space:]]*)?[(]([^)]*)[)][[:space:]]*=>`)
	jsParamDocRE = regexp.MustCompile(`@param[[:space:]]+[{]([^}]+)[}][[:space:]]+([A-Za-z_$][A-Za-z0-9_$]*)`)
	jsReturnDocRE = regexp.MustCompile(`@returns?[[:space:]]+[{]([^}]+)[}]`)
)

const pythonXRayProgram = `import contextlib, importlib, importlib.util, inspect, json, math, os, sys, typing
def mapped(annotation):
    if annotation is inspect.Signature.empty: return "any", "dynamic"
    if annotation is None or annotation is type(None): return "nothing", "declared"
    if annotation is bool: return "boolean", "declared"
    if annotation in (int, float): return "number", "declared"
    if annotation is str: return "text", "declared"
    if annotation is typing.Any: return "any", "declared"
    origin, args = typing.get_origin(annotation), typing.get_args(annotation)
    if origin in (list, typing.List, tuple, typing.Tuple, set, typing.Set):
        return "list of " + (mapped(args[0])[0] if args else "any"), "declared"
    if origin in (dict, typing.Dict) or annotation is dict: return "dictionary", "declared"
    if annotation in (list, tuple, set): return "list of any", "declared"
    if isinstance(annotation, str):
        raw = annotation.strip().strip("\"'").replace("typing.", "")
        aliases = {"int":"number","float":"number","str":"text","bool":"boolean","dict":"dictionary","Dict":"dictionary","None":"nothing","NoneType":"nothing","Any":"any"}
        if raw in aliases: return aliases[raw], "declared"
        if raw.startswith(("list[","List[","tuple[","Tuple[")) and raw.endswith("]"):
            inner = raw[raw.find("[")+1:-1].split(",",1)[0].strip()
            return "list of " + aliases.get(inner,"any"), "declared"
        if raw.startswith(("dict[","Dict[")): return "dictionary", "declared"
    return "any", "declared"
def safe_literal(value):
    value_type = type(value)
    if value is None or value_type in (bool, int, str):
        return True
    if value_type is float:
        return math.isfinite(value)
    if value_type in (list, tuple):
        return all(safe_literal(item) for item in value)
    if value_type is dict:
        return all(type(key) is str and safe_literal(item) for key, item in value.items())
    return False

def default_value(value):
    if value is inspect.Parameter.empty: return False, ""
    if safe_literal(value):
        try:
            return True, json.dumps(value, ensure_ascii=False, separators=(",", ":"), allow_nan=False)
        except Exception:
            pass
    return True, "<default>"
request = json.load(sys.stdin)
base = request.get("base_dir") or os.getcwd()
name = request["module"]
try:
    os.chdir(base)
    if name.endswith(".py") or os.path.isfile(name):
        target = os.path.abspath(name)
        sys.path.insert(0, os.path.dirname(target))
        spec = importlib.util.spec_from_file_location("_tell_xray_module", target)
        if spec is None or spec.loader is None: raise ImportError("cannot load " + target)
        module = importlib.util.module_from_spec(spec)
        with contextlib.redirect_stdout(sys.stderr): spec.loader.exec_module(module)
    else:
        if base not in sys.path: sys.path.append(base)
        with contextlib.redirect_stdout(sys.stderr): module = importlib.import_module(name)
    functions = []
    for symbol, value in sorted(vars(module).items()):
        if symbol.startswith("_") or inspect.isclass(value) or not callable(value): continue
        if not (inspect.isroutine(value) or inspect.isfunction(value) or inspect.isbuiltin(value)): continue
        try: signature = inspect.signature(value)
        except (TypeError, ValueError): signature = None
        try: hints = typing.get_type_hints(value)
        except Exception: hints = getattr(value, "__annotations__", {}) or {}
        params = []
        if signature is not None:
            for param in signature.parameters.values():
                typ, confidence = mapped(hints.get(param.name, param.annotation))
                has_default, default = default_value(param.default)
                params.append({"name":param.name,"type":typ,"confidence":confidence,"default":default,"has_default":has_default,"optional":has_default})
        annotation = hints.get("return", signature.return_annotation if signature else inspect.Signature.empty)
        return_type, return_confidence = mapped(annotation)
        declared = return_confidence == "declared" and all(p["confidence"] == "declared" for p in params)
        functions.append({"name":symbol,"parameters":params,"return_type":return_type,"return_confidence":return_confidence,"confidence":"declared" if declared else "dynamic","docstring":inspect.getdoc(value) or ""})
    path = getattr(module, "__file__", "") or ""
    print(json.dumps({"source_path":os.path.realpath(path) if path else "","functions":functions},ensure_ascii=False))
except Exception as error:
    print(json.dumps({"error":type(error).__name__ + ": " + str(error)}))
`

const javaScriptXRayProgram = `import fs from "node:fs";
import path from "node:path";
import { createRequire } from "node:module";
import { pathToFileURL, fileURLToPath } from "node:url";
function read(file) { try { return fs.readFileSync(file,"utf8"); } catch { return ""; } }
function splitParams(s) {
  const out=[]; let start=0,depth=0,quote="",escape=false;
  for(let i=0;i<s.length;i++){const c=s[i];if(quote){if(escape)escape=false;else if(c==="\\")escape=true;else if(c===quote)quote="";continue;}
    if(c==="'"||c==='"'||c.charCodeAt(0)===96){quote=c;continue;}
    if("<([{".includes(c))depth++; if(">)]}".includes(c))depth--; if(c===","&&depth===0){out.push(s.slice(start,i));start=i+1;}}
  if(s.slice(start).trim())out.push(s.slice(start)); return out;
}
function params(fn) {
  let text=""; try{text=Function.prototype.toString.call(fn);}catch{}
  let m=text.match(/^[^(]*\(([^)]*)\)/s)||text.match(/^\s*([^=()]+?)\s*=>/s); const raw=m?(m[1]||""):"";
  const found = splitParams(raw).map((p,i)=>{const def=p.includes("=");const n=p.trim().replace(/^\.\.\./,"").split(/[=:=]/,1)[0].trim();
    return {name:/^[A-Za-z_$][A-Za-z0-9_$]*$/.test(n)?n:"arg"+i,type:"any",confidence:"dynamic",has_default:def,optional:def,default:def?p.trim().slice(p.indexOf("=")+1).trim():""};});
  const declaredLength = Number.isInteger(fn.length) ? fn.length : 0;
  for (let i = found.length; i < declaredLength; i++) {
    found.push({name:"arg"+i,type:"any",confidence:"dynamic",has_default:false,optional:false,default:""});
  }
  return found;
}
try {
 const req=JSON.parse(fs.readFileSync(0,"utf8"));const cwd=path.resolve(req.base_dir||process.cwd());const spec=req.module;
 const isPath=path.isAbsolute(spec)||spec.startsWith("./")||spec.startsWith("../")||/\.(?:m?js|cjs)$/i.test(spec);
 const require=createRequire(path.join(cwd,".tell-xray-resolver.cjs"));let resolved="";
 if(isPath)resolved=path.resolve(cwd,spec);else if(!spec.startsWith("node:")){try{resolved=require.resolve(spec);}catch{}}
 let mod;try{mod=await import(isPath?pathToFileURL(resolved).href:spec);}catch(e){mod=require(isPath?resolved:spec);}
 const found=new Map();const add=(n,v)=>{if(typeof v!=="function"||/^class\s/.test(Function.prototype.toString.call(v)))return;if(!found.has(n))found.set(n,{name:n,parameters:params(v),return_type:"any",return_confidence:"dynamic",confidence:"dynamic",docstring:""});};
 for(const [n,v] of Object.entries(mod||{})){add(n,v);if(n==="default"&&v&&typeof v==="object")for(const [k,x] of Object.entries(v))add(k,x);}
 let sourcePath="";try{const u=import.meta.resolve(spec);if(u.startsWith("file:"))sourcePath=fileURLToPath(u);}catch{}if(!sourcePath)sourcePath=resolved;
 const sourceText=sourcePath?read(sourcePath):"";let typesText="", typesPath="";
 if(sourcePath){const d=path.dirname(sourcePath),ext=path.extname(sourcePath),stem=sourcePath.slice(0,-ext.length);
   const candidates=[stem+".d.ts",stem+".d.mts",stem+".d.cts",path.join(d,"index.d.ts")];let cur=d;
   for(let i=0;i<8;i++){const p=read(path.join(cur,"package.json"));if(p){try{const j=JSON.parse(p);if(j.types)candidates.unshift(path.resolve(cur,j.types));if(j.typings)candidates.unshift(path.resolve(cur,j.typings));}catch{}}
    const up=path.dirname(cur);if(up===cur)break;cur=up;}
   for(const f of candidates){const t=read(f);if(t){typesText=t;typesPath=f;break;}}
 }
 process.stdout.write("\u001eTELL_XRAY\u001e"+JSON.stringify({source_path:sourcePath,source_text:sourceText,types_text:typesText,types_path:typesPath,functions:[...found.values()]})+"\n");
} catch(e){process.stdout.write("\u001eTELL_XRAY\u001e"+JSON.stringify({error:(e.name||"Error")+": "+(e.message||String(e))})+"\n");}
`

func XRaySource(source, filename string) (*XRayDocument, error) {
	base := "."
	if filename != "" && filename != "-" {
		absolute, err := filepath.Abs(filename)
		if err != nil {
			return nil, err
		}
		base = filepath.Dir(absolute)
	}
	result := &XRayDocument{Version: 1, Imports: []XRayImport{}}
	seen := map[string]bool{}
	var code strings.Builder
	for _, raw := range strings.Split(source, "\n") {
		line := strings.TrimSpace(cleanLine(raw))
		if line == "" {
			continue
		}
		code.WriteString(line)
		code.WriteByte('\n')
		line = strings.TrimSuffix(line, ".")
		var library, module, alias string
		if match := xrayPythonImportRE.FindStringSubmatch(line); match != nil {
			library, module = "python", strings.TrimSpace(match[1])
			if left, right, ok := splitFoldOnce(module, " as "); ok {
				module, alias = left, right
			}
		} else if match := xrayJSImportRE.FindStringSubmatch(line); match != nil {
			library, module = "javascript", strings.TrimSpace(match[1])
			if left, right, ok := splitFoldOnce(module, " as "); ok {
				module, alias = left, right
			}
		} else {
			continue
		}
		module = strings.Trim(strings.TrimSpace(module), "\"'")
		if alias == "" {
			if library == "python" {
				if strings.HasSuffix(strings.ToLower(module), ".py") {
					alias = filepath.Base(strings.TrimSuffix(module, filepath.Ext(module)))
				} else {
					alias = module[strings.LastIndex(module, ".")+1:]
				}
			} else {
				alias = defaultJavaScriptAlias(module)
			}
		}
		key := library + "::" + module + "::" + alias
		if seen[key] {
			continue
		}
		seen[key] = true
		item := XRayImport{
			Alias: alias, Library: library, Module: module,
			RuntimeStatus: "unavailable", Exports: []XRayFunction{},
		}
		metadata, err := inspectXRayModule(library, module, base)
		if err != nil {
			item.Error = err.Error()
		} else {
			item.RuntimeStatus, item.SourcePath, item.Exports = "ready", metadata.SourcePath, metadata.Functions
			if library == "javascript" {
				applyJavaScriptMetadata(&item, metadata.TypesText, metadata.SourceText)
			}
		}
		result.Imports = append(result.Imports, item)
	}
	usedCalls := xrayCallRE.FindAllStringSubmatch(code.String(), -1)
	sort.Slice(result.Imports, func(i, j int) bool {
		return result.Imports[i].Alias < result.Imports[j].Alias
	})
	for i := range result.Imports {
		used := map[string]bool{}
		for _, match := range usedCalls {
			if match[1] == result.Imports[i].Alias {
				used[match[2]] = true
			}
		}
		for name := range used {
			result.Imports[i].UsedFunctions = append(result.Imports[i].UsedFunctions, name)
		}
		sort.Strings(result.Imports[i].UsedFunctions)
		for j := range result.Imports[i].Exports {
			result.Imports[i].Exports[j].Used = used[result.Imports[i].Exports[j].Name]
		}
	}
	return result, nil
}
func XRayFile(filename string)(*XRayDocument,error){data,err:=os.ReadFile(filename);if err!=nil{return nil,fmt.Errorf("cannot read Tell source %q: %w",filename,err)};return XRaySource(string(data),filename)}
func InspectForeignModule(library,module,base string)(XRayImport,error){
	library=strings.ToLower(strings.TrimSpace(library));if library=="js"{library="javascript"}
	if library!="python"&&library!="javascript"{return XRayImport{},fmt.Errorf("unsupported foreign library %q",library)}
	md,err:=inspectXRayModule(library,module,base);item:=XRayImport{Alias:module,Library:library,Module:module,RuntimeStatus:"unavailable",Exports:[]XRayFunction{}}
	if err!=nil{item.Error=err.Error();return item,err};item.RuntimeStatus,item.SourcePath,item.Exports="ready",md.SourcePath,md.Functions
	if library=="javascript"{applyJavaScriptMetadata(&item,md.TypesText,md.SourceText)};return item,nil
}
func xrayMtime(path string) int64 {
	if path == "" { return 0 }
	info, err := os.Stat(path)
	if err != nil { return 0 }
	return info.ModTime().UnixNano()
}
func inspectXRayModule(library,module,base string)(xrayMetadata,error){
	if base=="" { base="." }
	key := library+"::"+filepath.Clean(base)+"::"+module
	xrayCache.RLock()
	cached,ok := xrayCache.entries[key]
	xrayCache.RUnlock()
	if ok && cached.sourceMtime == xrayMtime(cached.metadata.SourcePath) && cached.typesMtime == xrayMtime(cached.metadata.TypesPath) {
		return cached.metadata,nil
	}
	var md xrayMetadata
	var err error
	if library=="javascript" { md,err=inspectJavaScriptXRay(module,base) } else { md,err=inspectPythonXRay(module,base) }
	if err != nil { return xrayMetadata{},err }
	xrayCache.Lock()
	xrayCache.entries[key]=xrayCacheEntry{metadata:md,sourceMtime:xrayMtime(md.SourcePath),typesMtime:xrayMtime(md.TypesPath)}
	xrayCache.Unlock()
	return md,nil
}
func foreignExecutable(env string,candidates ...string)(string,error){if p:=strings.TrimSpace(os.Getenv(env));p!=""{return p,nil};for _,c:=range candidates{if p,e:=exec.LookPath(c);e==nil{return p,nil}};return "",fmt.Errorf("no executable found (set %s or add runtime to PATH)",env)}
func inspectPythonXRay(module,base string)(xrayMetadata,error){
	exe,err:=foreignExecutable("TELL_PYTHON_EXECUTABLE","python3","python");if err!=nil{return xrayMetadata{},fmt.Errorf("Python X-Ray unavailable: %w",err)}
	input,_:=json.Marshal(map[string]string{"module":module,"base_dir":base});ctx,cancel:=context.WithTimeout(context.Background(),20*time.Second);defer cancel()
	cmd:=exec.CommandContext(ctx,exe,"-c",pythonXRayProgram);cmd.Stdin=bytes.NewReader(input);out:=foreignLimitedBuffer{max:foreignWorkerMaxLine};stderr:=foreignLimitedBuffer{max:foreignWorkerStderrLimit};cmd.Stdout,cmd.Stderr=&out,&stderr
	if err=cmd.Run();err!=nil{if ctx.Err()==context.DeadlineExceeded{return xrayMetadata{},fmt.Errorf("Python X-Ray for %s timed out",module)};return xrayMetadata{},fmt.Errorf("Python X-Ray failed: %s",strings.TrimSpace(stderr.String()))}
	if out.wasTruncated(){return xrayMetadata{},fmt.Errorf("Python X-Ray response exceeded %d bytes",foreignWorkerMaxLine)}
	var md xrayMetadata;if err=json.Unmarshal(bytes.TrimSpace(out.Bytes()),&md);err!=nil{return md,fmt.Errorf("invalid Python X-Ray response: %w",err)};if md.Error!=""{return md,fmt.Errorf("Python module %s: %s",module,md.Error)};return md,nil
}
func inspectJavaScriptXRay(module,base string)(xrayMetadata,error){
	exe,err:=foreignExecutable("TELL_NODE_EXECUTABLE","node");if err!=nil{return xrayMetadata{},fmt.Errorf("JavaScript X-Ray unavailable: %w",err)}
	input,_:=json.Marshal(map[string]string{"module":module,"base_dir":base});ctx,cancel:=context.WithTimeout(context.Background(),20*time.Second);defer cancel()
	cmd:=exec.CommandContext(ctx,exe,"--input-type=module","-e",javaScriptXRayProgram);cmd.Dir=base;cmd.Stdin=bytes.NewReader(input);out:=foreignLimitedBuffer{max:foreignWorkerMaxLine};stderr:=foreignLimitedBuffer{max:foreignWorkerStderrLimit};cmd.Stdout,cmd.Stderr=&out,&stderr
	if err=cmd.Run();err!=nil{if ctx.Err()==context.DeadlineExceeded{return xrayMetadata{},fmt.Errorf("JavaScript X-Ray for %s timed out",module)};return xrayMetadata{},fmt.Errorf("JavaScript X-Ray failed: %s",strings.TrimSpace(stderr.String()))}
	if out.wasTruncated(){return xrayMetadata{},fmt.Errorf("JavaScript X-Ray response exceeded %d bytes",foreignWorkerMaxLine)}
	const marker = string(rune(30)) + "TELL_XRAY" + string(rune(30));text:=out.String();index:=strings.LastIndex(text,marker);if index<0{return xrayMetadata{},fmt.Errorf("JavaScript X-Ray returned no response: %s",strings.TrimSpace(stderr.String()))}
	var md xrayMetadata;if err=json.Unmarshal([]byte(strings.TrimSpace(text[index+len(marker):])),&md);err!=nil{return md,fmt.Errorf("invalid JavaScript X-Ray response: %w",err)};if md.Error!=""{return md,fmt.Errorf("JavaScript module %s: %s",module,md.Error)};return md,nil
}
func applyJavaScriptMetadata(item *XRayImport,types,source string){
	joined:=types+string(rune(10))+source
	matches:=jsFunctionRE.FindAllStringSubmatch(joined,-1)
	matches=append(matches,jsVariableFunctionRE.FindAllStringSubmatch(joined,-1)...)
	for _,m:=range matches { mergeJavaScriptSignature(item,m) }
	for _,m:=range jsSourceArrowRE.FindAllStringSubmatch(source,-1) {
		if len(m) < 7 { continue }
		name := m[4]
		found := false
		for _,function := range item.Exports { if function.Name == name { found = true; break } }
		if !found { continue }
		synthetic := make([]string,8)
		synthetic[1], synthetic[5], synthetic[6] = m[1], name, m[6]
		mergeJavaScriptSignature(item,synthetic)
	}
	sort.Slice(item.Exports,func(i,j int)bool{return item.Exports[i].Name<item.Exports[j].Name})
}
func mergeJavaScriptSignature(item *XRayImport,m []string) {
	if len(m)<8 { return }
	name,params,ret:=m[5],m[6],strings.TrimSpace(strings.TrimPrefix(m[7],":"))
	doc:="";if m[1]!=""{doc=strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(m[1]),"/**"),"*/"))}
	index:=-1;for i:=range item.Exports{if item.Exports[i].Name==name{index=i;break}}
	if index<0{item.Exports=append(item.Exports,XRayFunction{Name:name,ReturnType:"any",ReturnConfidence:"dynamic",Confidence:"dynamic"});index=len(item.Exports)-1}
	fn:=&item.Exports[index]
	declared:=parseJSTypedParameters(params)
	for _,parameter := range declared {
		parameterIndex := -1
		for i := range fn.Parameters { if fn.Parameters[i].Name == parameter.Name { parameterIndex = i; break } }
		if parameterIndex < 0 {
			fn.Parameters = append(fn.Parameters, parameter)
			continue
		}
		existing := &fn.Parameters[parameterIndex]
		if parameter.Confidence == "declared" {
			existing.Type, existing.Confidence = parameter.Type, "declared"
		}
		if parameter.Optional { existing.Optional = true }
		if parameter.HasDefault { existing.Default, existing.HasDefault = parameter.Default, true }
	}
	if ret!=""{fn.ReturnType,fn.ReturnConfidence=mapJavaScriptType(ret),"declared"}
	for _,tag:=range jsParamDocRE.FindAllStringSubmatch(doc,-1){for p:=range fn.Parameters{if fn.Parameters[p].Name==tag[2]&&tag[1]!=""{fn.Parameters[p].Type,fn.Parameters[p].Confidence=mapJavaScriptType(tag[1]),"declared"}}}
	if tag:=jsReturnDocRE.FindStringSubmatch(doc);len(tag)>1{fn.ReturnType,fn.ReturnConfidence=mapJavaScriptType(tag[1]),"declared"}
	if doc!=""{fn.Docstring=cleanJSDoc(doc)}
	complete:=fn.ReturnConfidence=="declared";for _,p:=range fn.Parameters{complete=complete&&p.Confidence=="declared"};if complete{fn.Confidence="declared"}
}
func parseJSTypedParameters(s string)[]XRayParameter{
	var out []XRayParameter;nameRE:=regexp.MustCompile(`^[A-Za-z_$][A-Za-z0-9_$]*$`)
	for _,part:=range splitJavaScriptParameters(s){part=strings.TrimSpace(strings.TrimPrefix(part,"..."));if part==""{continue};pair:=strings.SplitN(part,":",2);name:=strings.TrimSpace(strings.TrimSuffix(pair[0],"?"));if i:=strings.Index(name,"=");i>=0{name=strings.TrimSpace(name[:i])};if !nameRE.MatchString(name){continue}
		p:=XRayParameter{Name:name,Type:"any",Confidence:"dynamic",Optional:strings.Contains(pair[0],"?")};if len(pair)==2{typ:=strings.TrimSpace(pair[1]);if i:=strings.Index(typ,"=");i>=0{p.Default,p.HasDefault=strings.TrimSpace(typ[i+1:]),true;typ=strings.TrimSpace(typ[:i])};if typ!=""{p.Type,p.Confidence=mapJavaScriptType(typ),"declared"}};out=append(out,p)}
	return out
}
func splitJavaScriptParameters(s string)[]string{
	var out []string;start,depth:=0,0;var quote byte;escape:=false
	for i:=0;i<len(s);i++{c:=s[i];if quote!=0{if escape{escape=false}else if c==92{escape=true}else if c==quote{quote=0};continue};if c==34||c==39||c==96{quote=c;continue};switch c{case '<','(','[','{':depth++;case '>',')',']','}':if depth>0{depth--}};if c==','&&depth==0{out=append(out,s[start:i]);start=i+1}}
	if strings.TrimSpace(s[start:])!=""{out=append(out,s[start:])};return out
}
func mapJavaScriptType(s string)string{
	t:=strings.TrimSpace(strings.TrimSuffix(strings.TrimSuffix(strings.TrimSpace(s),"| undefined"),"| null"))
	switch strings.ToLower(t){case "number","bigint":return "number";case "string":return "text";case "boolean":return "boolean";case "void","undefined","null","never":return "nothing";case "object","record<string, unknown>","record<string, any>":return "dictionary";case "any","unknown","*":return "any"}
	if strings.HasSuffix(t,"[]"){return "list of "+mapJavaScriptType(strings.TrimSuffix(t,"[]"))}
	if strings.HasPrefix(t,"Promise<")||strings.HasPrefix(t,"PromiseLike<"){a,b:=strings.Index(t,"<"),strings.LastIndex(t,">");if a>=0&&b>a{return mapJavaScriptType(t[a+1:b])}}
	if strings.HasPrefix(t,"Array<")||strings.HasPrefix(t,"ReadonlyArray<"){a,b:=strings.Index(t,"<"),strings.LastIndex(t,">");if a>=0&&b>a{return "list of "+mapJavaScriptType(t[a+1:b])}}
	if strings.HasPrefix(t,"Record<")||strings.HasPrefix(t,"{"){return "dictionary"};return "any"
}
func cleanJSDoc(s string)string{var out []string;for _,line:=range strings.FieldsFunc(s, func(r rune) bool { return r == 10 || r == 13 }){line=strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line),"*"));if line==""||strings.HasPrefix(line,"@"){continue};out=append(out,line)};return strings.TrimSpace(strings.Join(out," "))}
