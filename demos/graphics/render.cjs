#!/usr/bin/env node
"use strict";
const fs=require("node:fs"),path=require("node:path"),{execFileSync}=require("node:child_process"),{chromium}=require("playwright");
const ROOT=path.resolve(__dirname,"../.."),OUT=path.join(ROOT,"assets/demos"),TMP=path.join(ROOT,".demo-graphics-tmp"),W=2560,H=1440,SLOT=6000,TOTAL=12600;
const D=[
["01-code-should-explain-itself","LANGUAGE IDENTITY","Code should explain itself",[
["code","A first look at Tell","The code reads like the intent.","Sentence-shaped statements make programs easier to scan, while a real parser and runtime keep the language precise.",["Explicit declarations","Readable output statements","Real execution—not pseudocode"],'Let developer be "Ada".\nSay "Hello, {developer}."',"Hello, Ada.","hello.tell",["DECLARE","INTERPOLATE","EXECUTE"]],
["compare","Clarity with structure","Readable does not mean vague.","Tell is structured source code—not free-form English or an AI prompt. Its grammar defines exactly what each statement means.",["Documented keywords and block forms","Deterministic parsing","Standalone Go runtime"],'name = "Ada"\nprint(f"Hello, {name}")','Let name be "Ada".\nSay "Hello, {name}."',"CONVENTIONAL FORM","TELL FORM"]]],
["02-why-tell","WHY TELL","A different way to read code",[
["compare","One idea, two expressions","Make intent visible at a glance.","The sentence-shaped form puts the action up front without changing the fact that source is parsed and executed as code.",["Consistent statement patterns","Familiar control-flow concepts","Approachable without being vague"],"score = 10\nscore += 5\nprint(score)","Let score be 10.\nSet score to score plus 5.\nSay score.","ASSIGN AND PRINT","SAY IT IN TELL"],
["cards","Built for practical programs","Friendly on the surface. Capable underneath.","Tell combines approachable statements with core programming constructs and a native-first execution path.",["Build programs, not just snippets","Keep source understandable","Grow into larger codebases"],[["01","Readable","Sentence-shaped statements"],["02","Structured","Functions, loops and modules"],["03","Native","Standalone Go executable"],["04","Connected","Optional Python and Node bridges"]]]]],
["03-quick-start","QUICK START","From download to first run",[
["flow","The first four steps","Get running without a toolchain detour.","The native binary runs ordinary Tell programs without requiring Go or Python on the target machine.",["Choose a binary for your OS and CPU","Check source before running","Use the built-in test runner"],[["01","DOWNLOAD","Get the native binary"],["02","CHECK","Validate a .tell file"],["03","RUN","Execute the program"],["04","TEST","Run the example suite"]]],
["code","Your first program","A tiny program is enough to begin.","Create a source file, run it with Tell, then expand into functions, collections or modules.",["No separate compiler install","Examples are included","A simple command-line workflow"],'Let developer be "Ada".\nSay "Hello, {developer}."',"Hello, Ada.","hello.tell",["tell --version","tell check","tell run"]]]],
["04-the-language","LANGUAGE","A language with real structure",[
["cards","The building blocks","Consistent syntax as programs grow.","Tell supports declarations, updates, decisions, loops, functions and local modules in a sentence-shaped form.",["Explicit block endings","Word operators and familiar symbols","A documented grammar"],[["LET","Variables","Declare and update values"],["IF","Decisions","Choose a path with conditions"],["FOR","Loops","Iterate over collections"],["TO","Functions","Reuse logic and return values"],["USE","Modules","Split code into local files"],["TRY","Errors","Raise and handle failures"]]],
["code","A real language example","Functions can call themselves.","Recursion, return values and string interpolation are implemented features of the Go runtime.",["Named function definitions","Recursive calls","Runtime output checked by tests"],"To factorial(n):\n    If n is at most 1:\n        Give back 1.\n    End if.\n    Give back n times factorial(n - 1).\nEnd function.","6 factorial is 720","factorial.tell",["FUNCTION","RECURSION","RETURN"]]]],
["05-what-you-get","FEATURES","More than readable syntax",[
["cards","Inside the language","The everyday essentials are here.","The Go runtime includes practical control flow, data structures, modules, objects, diagnostics and testing.",["Dynamic mode is the default","Typed checks are opt-in and incremental","Subsystem maturity varies"],[["01","Control flow","Conditions, loops and functions"],["02","Collections","Lists, tuples, sets and dictionaries"],["03","Objects","Constructors, fields and methods"],["04","Modules","Local imports and public exports"],["05","Reliability","Errors, diagnostics and tests"],["06","Tooling","CLI, formatter, REPL and bytecode"]]],
["cards","A wider toolkit","Choose the right tool for the job.","The standard library and optional bridges make Tell useful beyond a single-file demonstration.",["Math, random and statistics APIs","JSON, date/time and CSV support","Optional foreign-language calls"],[["{}","JSON","Read and write structured data"],["∑","Math","Numeric and statistics helpers"],["▤","CSV","Work with tabular files"],["PY","Python","Call installed public functions"],["JS","JavaScript","Use Node.js modules"],["PKG","Packages","Optional Luna integration"]]]]],
["06-how-it-works","EXECUTION","How Tell runs your code",[
["flow","The primary runtime","Source becomes executable structure.","The Go runtime parses Tell source into structured representations before the interpreter executes it.",["Lexer and parser build program structure","The interpreter is the broadest path","Diagnostics point back to source"],[["01","SOURCE","Your .tell program"],["02","LEX + PARSE","Tokens and syntax tree"],["03","AST","Structured program"],["04","RUNTIME","Evaluate the program"]]],
["stack","Three execution paths","Different engines. Different boundaries.","The interpreter is the default. Bytecode and JIT are additional paths for supported subsets—not universal replacements.",["Interpreter: broadest support","Bytecode: versioned .tbc files on the Go VM","JIT: narrow typed-numeric subset on Linux x86-64"],[["INTERPRETER","Default · broadest Go-runtime path"],["BYTECODE VM","Supported subset · portable .tbc artifact"],["NATIVE JIT","Experimental · eligible numeric functions"]],"UNSUPPORTED CONSTRUCTS FALL BACK OR ARE REJECTED"]]],
["07-the-wider-tell-toolchain","TOOLCHAIN","One language, several tools",[
["hub","The toolchain map","The Go runtime is the centre of the workflow.","The native runtime is recommended for ordinary Tell programs. Other components serve specialised purposes.",["Tell: primary Go runtime","TellC: separate typed LLVM dialect","Studio: early desktop editor"],"TELL",[["GO","Native runtime"],["LLVM","TellC compiler"],["UI","Tell Studio"],["PY","Legacy Python"]]],
["cards","Know the boundaries","Related projects are not interchangeable.","Each tool has its own language boundary and level of completeness. The repository documents those limits explicitly.",["TellC uses a separate strongly typed dialect","Studio is currently a single-file editor","Python remains deprecated compatibility"],[["GO","Tell runtime","Recommended for ordinary programs"],["C++","TellC","C++17 and LLVM compiler"],["RS","Tell Studio","Early Rust/GPUI editor"],["PY","Python runtime","Deprecated compatibility component"]]]]],
["08-examples-worth-opening","EXAMPLES","Learn by opening real programs",[
["cards","Explore the examples","Start small, then follow the ideas.","The examples directory is a practical tour of syntax and the runtime's implemented capabilities.",["Run examples with the native CLI","Read the matching language guide","Use examples as testable starting points"],[["01","hello.tell","A minimal first program"],["02","features.tell","Functions, loops and decisions"],["03","factorial.tell","Recursive function calls"],["04","sets.tell","Set operations"],["05","tuples.tell","Tuple values"],["06","modules.tell","Local module imports"]]],
["flow","Follow a program's shape","Build a mental model as you read.","A function example can introduce declarations, control flow, recursion and returned values in one compact file.",["Read the function signature","Trace the condition and recursive call","Compare with runtime output"],[["01","DEFINE","Read the function"],["02","BRANCH","Check the stopping case"],["03","RECURSE","Call with a smaller value"],["04","RETURN","Combine the results"]]]]],
["09-documentation","DOCUMENTATION","The docs are part of the toolchain",[
["stack","Documentation map","Find the right guide for the question.","Documentation separates the portable language contract from implementation-specific behaviour and experimental features.",["Start with the language specification","Use runtime guides for implementation details","Check the audit for known gaps"],[["LANGUAGE SPECIFICATION","Grammar and portable core"],["RUNTIME GUIDES","CLI · collections · modules · objects"],["ENGINEERING NOTES","Architecture · security · audit"]],"DOCUMENTED BEHAVIOUR · EXPLICIT LIMITATIONS"],
["cards","Reference shelf","A guide for each major area.","The docs cover core syntax, execution engines, collections, interoperability and the security model.",["CLI reference for commands and flags","Engine guide for interpreter, VM and JIT","Security notes before running untrusted code"],[["SPEC","Language","Grammar and portable core"],["CLI","Commands","Run, check, format and test"],["VM","Execution","Interpreter, bytecode and JIT"],["DATA","Collections","Lists, sets, maps and tuples"],["API","Interop","Python and Node bridges"],["SAFE","Security","Permissions and execution effects"]]]]],
["10-build-and-test","BUILD & TEST","Build it. Check it. Test it.",[
["flow","Validation pipeline","A visible path from source to confidence.","The recording workflow builds the native executable and runs Go checks and Tell source tests before producing media.",["Go package tests and vet","Native runtime build","Tell example and source-test checks"],[["01","TEST","go test ./..."],["02","VET","go vet ./..."],["03","BUILD","Compile native Tell"],["04","VERIFY","Run Tell examples"]]],
["cards","What gets checked","Several layers, not one green tick.","Automated checks exercise compiler/runtime packages and representative programs across supported execution paths.",["Example output is checked","Bytecode execution is exercised","Eligible JIT example is validated"],[["GO","Go tests","Runtime package coverage"],["✓","Go vet","Static analysis checks"],["TELL","Source tests","Examples and assertions"],["VM",".tbc","Build and execute bytecode"],["JIT","Native tier","Eligible numeric example"],["SBOM","Release","Build metadata and notices"]]]]],
["11-project-status","PROJECT STATUS","Know what is ready—and what is not",[
["cards","Current maturity","The primary runtime leads the project.","The Go runtime is recommended for new programs. Typed checks, bytecode, JIT, TellC and Studio have narrower scopes.",["Dynamic Tell is the broadest supported path","Experimental features are labelled","The engineering audit tracks gaps"],[["PRIMARY","Go runtime","Recommended · broadest path"],["INCREMENTAL","Typed Tell","Opt-in checks and signatures"],["SUBSET","Bytecode VM","Supported .tbc subset"],["EXPERIMENTAL","Native JIT","Narrow Linux x86-64 tier"],["SEPARATE","TellC","Typed C++/LLVM dialect"],["EARLY","Studio","Single-file editor foundation"]]],
["stack","Boundaries matter","A feature list should include its limits.","The project does not claim full compiler coverage, a complete debugger, a universal package resolver or a sandbox.",["Some constructs are interpreter-only","Package recipes have platform limits","Programs use the launching user's permissions"],[["SUPPORTED CORE","Use the documented Go-runtime path"],["EXPERIMENTAL PATHS","Check the specific engine boundary"],["NOT A SANDBOX","Only run code you trust"]],"READ THE SUBSYSTEM GUIDE BEFORE RELYING ON A LIMIT"]]],
["12-contributing","CONTRIBUTING","Good contributions start with clarity",[
["flow","A practical contribution loop","Make a change that fits the language.","Start from an issue or a clear improvement, read the specification, then add tests for changed behaviour.",["Check known limitations first","Keep experimental status explicit","Document user-visible behaviour"],[["01","EXPLORE","Issue and engineering audit"],["02","UNDERSTAND","Read the specification"],["03","IMPLEMENT","Change code and docs"],["04","VERIFY","Run relevant tests"]]],
["cards","Before opening a pull request","Leave the project easier to understand.","Strong contributions include a focused diff, tests that prove the behaviour and docs that explain new boundaries.",["Run relevant Go and Python suites","Keep parser and runtime aligned","Use issues and pull requests for discussion"],[["01","Focused diff","One coherent change"],["02","Regression tests","Cover new behaviour"],["03","Clear docs","Explain syntax and limits"],["04","Reviewable PR","Describe intent and validation"]]]]],
["13-license","LICENSE","Open source, with clear terms",[
["cards","MIT at a glance","Simple permissions. Keep the notice.","The MIT License permits use, modification, distribution and sublicensing, subject to preserving the copyright and permission notice.",["Use and modify the software","Redistribute copies","Include the license notice"],[["USE","Use","Run the software"],["CHANGE","Modify","Adapt the source"],["SHARE","Distribute","Share copies and changes"],["NOTICE","Preserve","Include copyright and permission text"]]],
["stack","Respect the dependencies","The project includes more than its own code.","Third-party components carry their own license terms. Review the notices file when redistributing the toolchain.",["MIT License applies to Tell itself","Third-party notices list dependency terms","Check licenses before bundling"],[["TELL SOURCE","MIT License"],["DEPENDENCIES","Individual third-party terms"],["DISTRIBUTION","Preserve required notices"]],"OPEN SOURCE · ATTRIBUTION STILL MATTERS"]]]
];
function e(x){return String(x==null?"":x).replace(/[&<>"']/g,c=>({"&":"&amp;","<":"&lt;",">":"&gt;",'"':"&quot;","'":"&#39;"}[c]));}
function cards(a){return '<div class="cards"><div class="cap">CAPABILITY MAP <b>BUILT IN / DOCUMENTED</b></div><div class="tiles">'+a.map((c,i)=>'<div class="tile t'+i+'"><small>'+e(c[0])+'</small><b>'+e(c[1])+'</b><span>'+e(c[2])+'</span><i></i></div>').join("")+'</div><div class="footcap">✳ &nbsp; A PRACTICAL LANGUAGE TOOLKIT</div></div>';}
function vis(s){
 if(s[0]==="code")return '<div class="codevis"><div class="bar"><i></i><i></i><i></i><b>'+e(s[7])+'</b><small>TELL SOURCE</small></div><div class="code">'+s[5].split("\n").map((l,i)=>'<div><em>'+String(i+1).padStart(2,"0")+'</em><span>'+e(l)+'</span></div>').join("")+'</div><div class="output"><small>● &nbsp; RUNTIME OUTPUT <b>SUCCESS</b></small><strong>'+e(s[6])+'</strong></div><div class="chips">'+(s[8]||[]).map(x=>'<i>'+e(x)+'</i>').join("")+'</div></div>';
 if(s[0]==="compare")return '<div class="compare"><div class="compare-card"><header>'+e(s[7])+'</header><pre>'+e(s[5])+'</pre><small>SOURCE FORM</small></div><div class="arrow">→</div><div class="compare-card good"><header>'+e(s[8])+'</header><pre>'+e(s[6])+'</pre><small>TELL SOURCE</small></div><div class="compare-note">SAME TASK · A MORE CONVERSATIONAL SHAPE</div></div>';
 if(s[0]==="flow")return '<div class="flow"><div class="cap">THE PATH <b>FROM SOURCE TO RESULT</b></div><div class="nodes">'+s[5].map((n,i)=>'<div class="node n'+i+'"><label>'+e(n[0])+'</label><b>'+e(n[1])+'</b><span>'+e(n[2])+'</span></div>').join('<i class="arrow">→</i>')+'</div><div class="flow-foot"><span></span> STEP BY STEP · TRACEABLE · TESTABLE</div></div>';
 if(s[0]==="stack")return '<div class="stack"><div class="cap">IMPLEMENTATION MAP <b>BOUNDARIES INCLUDED</b></div><div class="layers">'+s[5].map((n,i)=>'<div class="layer l'+i+'"><label>0'+(i+1)+'</label><div><b>'+e(n[0])+'</b><span>'+e(n[1])+'</span></div><i></i></div>').join('<div class="down">↓</div>')+'</div><div class="stack-foot">'+e(s[6]||"ONE PROJECT · CLEAR COMPONENT ROLES")+'</div></div>';
 if(s[0]==="hub")return '<div class="hub"><div class="orbit"></div><div class="orbit second"></div><div class="core"><b>'+e(s[5])+'</b><small>CORE RUNTIME</small></div>'+s[6].map((n,i)=>'<div class="sat sat'+i+'"><b>'+e(n[0])+'</b><span>'+e(n[1])+'</span></div>').join("")+'<div class="hub-foot">RELATED TOOLS · DISTINCT RESPONSIBILITIES</div></div>';
 return cards(s[5]);
}
function scene(s,sec,i){return '<section class="scene"><div class="inside"><header><div class="brand"><b>T</b> TELL <i>/</i> VISUAL FIELD GUIDE</div><label>'+e(sec[1])+' · '+e(sec[0].slice(0,2))+'</label></header><main><div class="visual">'+vis(s)+'</div><aside><div class="tag">◦ &nbsp; '+e(s[1])+'</div><h1>'+e(s[2])+'</h1><p>'+e(s[3])+'</p><ul>'+s[4].map((x,j)=>'<li><i class="b'+j+'"></i>'+e(x)+'</li>').join("")+'</ul><div class="meta">✳ &nbsp; '+e(sec[2])+'</div></aside></main><footer><span>OPEN SOURCE PROGRAMMING LANGUAGE</span><div><i></i></div><b>0'+(i+1)+' <small>/ 02</small></b></footer></div></section>';}
const MODULE_ROOT=process.env.NODE_PATH||path.join(ROOT,"node_modules");
const FONT_FILE=path.join(MODULE_ROOT,"@fontsource-variable","space-grotesk","files","space-grotesk-latin-wght-normal.woff2");
const ICON_DIR=path.join(MODULE_ROOT,"lucide-static","icons");
if(!fs.existsSync(FONT_FILE)) throw new Error("Missing bundled Space Grotesk font: "+FONT_FILE);
if(!fs.existsSync(ICON_DIR)) throw new Error("Missing Lucide SVG icon package: "+ICON_DIR);
const FONT_DATA=fs.readFileSync(FONT_FILE).toString("base64");
const ICON_COLOURS=["#C65336","#526A43","#D39A2E","#7B4A34","#74845C","#B85B3D"];
const ICON_NAMES=["book-open","layers","terminal","workflow","database","shield-check","code-2","rocket","git-branch","file-check","compass","package","braces","bug","heart-handshake","play-circle","download","scan-search","check-circle-2","cpu"];
const ICON_CACHE=new Map();
function iconSvg(name,colour="#C65336"){
  if(!ICON_CACHE.has(name)){
    const file=path.join(ICON_DIR,name+".svg");
    if(!fs.existsSync(file)) throw new Error("Missing Lucide icon: "+name);
    ICON_CACHE.set(name,fs.readFileSync(file,"utf8"));
  }
  return ICON_CACHE.get(name).replace("<svg ","<svg width=\"38\" height=\"38\" aria-hidden=\"true\" ").replace(/stroke="currentColor"/g,'stroke="'+colour+'"');
}
function iconFor(index,colour){return '<span class="tile-icon">'+iconSvg(ICON_NAMES[index%ICON_NAMES.length],colour)+'</span>';}
function cards(a){return '<div class="cards"><div class="cap">CAPABILITY MAP <b>BUILT IN / DOCUMENTED</b></div><div class="tiles">'+a.map((c,i)=>'<div class="tile t'+i+'"><div class="tile-top"><small>'+e(c[0])+'</small>'+iconFor(i,ICON_COLOURS[i%ICON_COLOURS.length])+'</div><b>'+e(c[1])+'</b><span>'+e(c[2])+'</span><i></i></div>').join("")+'</div><div class="footcap"><span>✳</span> A PRACTICAL LANGUAGE TOOLKIT</div></div>';}
const css=String.raw`
@font-face{font-family:"Space Grotesk";src:url(data:font/woff2;base64,${FONT_DATA}) format("woff2");font-style:normal;font-weight:300 700;font-display:block}
:root{--paper:#F3EBDD;--paper-light:#FFFDF7;--paper-mid:#E8DEC9;--ink:#24271F;--muted:#66695E;--line:#D8CEB9;--terra:#C65336;--olive:#526A43;--ochre:#D39A2E;--shadow:#453A2918}
*{box-sizing:border-box}
html,body{margin:0;width:2560px;height:1440px;overflow:hidden;background:var(--paper);color:var(--ink);font-family:"Space Grotesk",Arial,sans-serif}
body{background:radial-gradient(ellipse at 11% 10%,#E7D6B9 0,transparent 37%),radial-gradient(ellipse at 92% 92%,#DFE4D1 0,transparent 34%),linear-gradient(135deg,#F6F0E5 0%,#EFE5D4 58%,#F5EDDE 100%)}
body:before{content:"";position:absolute;inset:0;opacity:.22;background-image:radial-gradient(#8B735022 .65px,transparent .65px);background-size:7px 7px;pointer-events:none}
.deck{position:absolute;inset:0}
.scene{position:absolute;inset:0;opacity:0;transform:translateY(16px) scale(.994);transition:opacity .7s ease,transform .7s ease}
.scene.active{opacity:1;transform:none}
.inside{height:100%;padding:58px 100px 42px;display:flex;flex-direction:column}
.inside>header{height:78px;display:flex;justify-content:space-between;align-items:center;border-bottom:2px solid #2F39251A;padding-bottom:18px;color:var(--muted);font-size:19px;letter-spacing:2px;font-weight:700}
.brand{display:flex;align-items:center;gap:15px;color:var(--ink)}
.brand b{width:48px;height:48px;display:grid;place-items:center;border-radius:15px;color:#FFF9EF;background:var(--terra);font-size:32px;font-weight:700;box-shadow:0 7px 20px #A2472A2C}
.brand i{font-style:normal;color:var(--terra);font-size:25px}
.inside>header label{font-size:17px;color:var(--olive);font-weight:700;letter-spacing:2.1px}
.inside main{flex:1;display:grid;grid-template-columns:1.32fr .88fr;gap:58px;align-items:center;padding:30px 0 24px;min-height:0}
.visual{height:930px;position:relative;overflow:hidden;border-radius:30px;border:2px solid #B7A98C;background:linear-gradient(145deg,#FBF7ED,#EFE5D3);box-shadow:0 24px 58px var(--shadow),inset 0 1px #FFFFFF}
.visual:before{content:"";position:absolute;inset:0;background:radial-gradient(ellipse at 15% 12%,#D9E1CB90,transparent 38%),radial-gradient(ellipse at 92% 90%,#F1D8BE88,transparent 40%);pointer-events:none}
aside{padding:0 18px 0 0}
aside .tag{font-size:19px;font-weight:700;color:var(--terra);letter-spacing:2.6px;text-transform:uppercase;margin-bottom:26px}
h1{font-size:100px;line-height:.99;letter-spacing:-3.8px;margin:0 0 29px;font-weight:700;max-width:900px;color:var(--ink)}
aside p{color:#555A4E;font-size:35px;line-height:1.38;margin:0 0 33px;max-width:860px;font-weight:400}
aside ul{list-style:none;padding:0;margin:0;display:grid;gap:19px}
aside li{display:flex;align-items:center;gap:16px;font-size:27px;line-height:1.24;color:#32382E;font-weight:500}
aside li i{width:13px;height:13px;flex:0 0 13px;border-radius:4px;background:var(--terra);transform:rotate(45deg)}
aside li .b1{background:var(--olive)}
aside li .b2{background:var(--ochre)}
.meta{margin-top:39px;padding-top:18px;border-top:2px solid #2F39251A;color:var(--olive);font-size:17px;font-weight:700;letter-spacing:1.5px;text-transform:uppercase}
footer{height:40px;display:flex;align-items:center;gap:25px;font-size:14px;color:#6D705F;letter-spacing:1.8px;font-weight:700}
footer>div{height:4px;flex:1;background:#B8B19F;border-radius:8px;overflow:hidden}
footer>div i{display:block;height:100%;width:100%;background:linear-gradient(90deg,var(--terra),var(--ochre),var(--olive));animation:grow 12s linear}
footer>b{font-size:17px;color:var(--ink)}
footer small{color:#858372;font-weight:500}
@keyframes grow{from{width:0}to{width:100%}}
@keyframes rise{from{opacity:0;transform:translateY(18px)}to{opacity:1;transform:none}}
@keyframes float{0%,100%{transform:translateY(0)}50%{transform:translateY(-9px)}}
.codevis,.compare,.flow,.stack,.hub,.cards{position:absolute;inset:0;padding:58px;display:flex;flex-direction:column;justify-content:center}
.bar{height:72px;display:flex;align-items:center;gap:12px;background:#293328;border:1px solid #293328;border-bottom:0;border-radius:19px 19px 0 0;padding:0 27px;color:#F7F0E5}
.bar>i{width:13px;height:13px;border-radius:50%;background:#D46A4E}
.bar>i:nth-child(2){background:#D6A640}
.bar>i:nth-child(3){background:#91A56E}
.bar b{margin-left:17px;font-size:22px;font-weight:600}
.bar small{margin-left:auto;color:#D8D2C2;letter-spacing:2px;font-size:15px;font-weight:700}
.code{min-height:390px;background:#283328;border:1px solid #293328;padding:47px 42px;display:flex;flex-direction:column;justify-content:center;gap:25px}
.code div{display:flex;gap:27px;white-space:pre;font:34px/1.45 "DejaVu Sans Mono",monospace;color:#F7F0E5}
.code em{font-style:normal;color:#9CA98C;font-size:22px}
.code div:nth-child(even) span{color:#F0B18B}
.output{padding:28px 34px 32px;border:2px solid #7C8F68;border-radius:0 0 20px 20px;background:#E0E8D4}
.output small{display:block;color:#526A43;font-size:16px;font-weight:700;letter-spacing:1.7px;margin-bottom:15px}
.output small b{float:right;color:#526A43}
.output strong{font:600 34px "DejaVu Sans Mono",monospace;color:#293B2A}
.chips{display:flex;gap:12px;margin-top:22px;flex-wrap:wrap}
.chips i{font-style:normal;padding:12px 18px;border-radius:10px;background:#F2D7C8;border:1px solid #D4A18B;color:#773F2B;font-size:15px;font-weight:700;letter-spacing:1.3px}
.compare{display:grid;grid-template-columns:1fr 62px 1fr;grid-template-rows:1fr 54px;gap:15px;align-items:center}
.compare-card{height:650px;border:2px solid #D0C4AC;border-radius:24px;background:#FFFDF7;display:flex;flex-direction:column;overflow:hidden;box-shadow:0 12px 25px #4A3F2D12;animation:rise .7s both}
.compare-card.good{border:3px solid var(--olive);animation-delay:.15s;background:#F9FAF2}
.compare-card header{min-height:86px;padding:0 25px;display:flex;align-items:center;background:#EDE5D6;font-size:18px;letter-spacing:1.4px;color:#596052;font-weight:700}
.compare-card.good header{color:#435638;background:#E4EBD9}
.compare-card pre{white-space:pre-wrap;padding:45px 24px;margin:0;flex:1;font:30px/1.85 "DejaVu Sans Mono",monospace;color:#343A30}
.compare-card.good pre{color:#405C39}
.compare-card>small{padding:18px 25px;border-top:1px solid #D8CEB9;color:#7C7767;font-size:14px;letter-spacing:2px;font-weight:700}
.arrow{text-align:center;color:var(--terra);font-size:54px;font-weight:700}
.compare-note{grid-column:1/4;text-align:center;color:#6A6B5A;font-size:15px;letter-spacing:2.4px;font-weight:700}
.cap{display:flex;justify-content:space-between;color:#6D715F;font-size:17px;letter-spacing:2px;font-weight:700;margin-bottom:42px}
.cap b{color:var(--terra);font-size:14px}
.nodes{display:flex;align-items:stretch}
.node{flex:1;min-height:390px;padding:25px 19px;border:2px solid #D2C6AE;border-radius:19px;background:#FFFDF7;display:flex;flex-direction:column;box-shadow:0 12px 24px #483C2B10;animation:rise .7s both}
.node:nth-child(3){animation-delay:.1s}
.node:nth-child(5){animation-delay:.2s}
.node:nth-child(7){animation-delay:.3s}
.node label{width:65px;height:65px;border-radius:18px;background:#F1D8CB;border:1px solid #D6A48C;display:grid;place-items:center;color:#A5482E;font-size:22px;font-weight:700;margin-bottom:43px}
.node b{color:#283127;font-size:25px;letter-spacing:1px;margin-bottom:20px;font-weight:700}
.node span{font-size:22px;line-height:1.4;color:#66695A}
.flow .arrow{width:32px;display:grid;place-items:center;color:var(--terra);font-size:28px}
.flow-foot{display:flex;align-items:center;gap:15px;margin-top:49px;color:#656B59;letter-spacing:1.8px;font-size:14px;font-weight:700}
.flow-foot span{width:60px;height:3px;background:linear-gradient(90deg,var(--terra),var(--ochre))}
.layers{display:flex;flex-direction:column;align-items:stretch;max-width:1040px;width:100%;margin:0 auto}
.layer{height:164px;padding:0 35px;display:flex;align-items:center;gap:29px;border:2px solid #D1C6B0;border-radius:21px;background:#FFFDF7;box-shadow:0 10px 22px #483C2B0D;animation:rise .7s both}
.layer.l1{margin:0 35px;animation-delay:.12s;background:#F6F1E5}
.layer.l2{margin:0 70px;animation-delay:.24s;background:#F0E8D9}
.layer label{width:67px;height:67px;border:2px solid #D7A08B;border-radius:18px;display:grid;place-items:center;color:#A84F35;background:#F6E2D7;font-size:20px;font-weight:700}
.layer div{display:flex;flex-direction:column;gap:13px}
.layer b{font-size:27px;letter-spacing:1px;color:#293128}
.layer span{font-size:21px;color:#686B5E}
.layer>i{margin-left:auto;width:10px;height:74px;border-radius:8px;background:linear-gradient(var(--terra),var(--ochre),var(--olive))}
.down{text-align:center;height:40px;line-height:40px;color:var(--terra);font-size:26px;font-weight:700}
.stack-foot{text-align:center;margin-top:35px;color:#707160;font-size:14px;letter-spacing:2px;font-weight:700}
.tiles{display:grid;grid-template-columns:1fr 1fr;gap:17px}
.tile{height:190px;padding:22px 25px;border:2px solid #D2C6AE;border-radius:19px;background:#FFFDF7;display:flex;flex-direction:column;justify-content:center;position:relative;overflow:hidden;box-shadow:0 10px 22px #483C2B0C;animation:rise .7s both}
.tile:nth-child(even){animation-delay:.1s}
.tile:nth-child(3n){animation-delay:.2s}
.tile-top{display:flex;align-items:center;justify-content:space-between;margin-bottom:12px}
.tile-top small{font-size:15px;letter-spacing:1.8px;color:#9D4B34;font-weight:700}
.tile-icon{width:50px;height:50px;border-radius:15px;background:#F3E2D5;display:grid;place-items:center}
.tile-icon svg{width:34px;height:34px}
.tile b{font-size:29px;line-height:1.05;color:#293128;margin-bottom:9px;font-weight:700}
.tile span:not(.tile-icon){font-size:21px;line-height:1.22;color:#65695C}
.tile>i{position:absolute;width:76px;height:76px;right:-38px;bottom:-38px;border-radius:50%;border:2px solid #C9B99A;opacity:.5}
.footcap{margin-top:24px;color:#707160;font-size:14px;letter-spacing:2px;font-weight:700}
.footcap span{color:var(--terra);font-size:23px;vertical-align:-2px}
.hub .core{position:absolute;left:50%;top:44%;transform:translate(-50%,-50%);width:280px;height:280px;border-radius:50%;background:radial-gradient(circle at 35% 30%,#75865D,#46593A 75%);border:3px solid #35472C;box-shadow:0 0 0 20px #7D8D6920,0 22px 44px #423A2A24;display:flex;flex-direction:column;align-items:center;justify-content:center;animation:float 5s ease-in-out infinite}
.core b{font-size:58px;letter-spacing:4px;color:#FFF8E9}
.core small{font-size:15px;letter-spacing:2px;color:#E7EBD9;margin-top:12px;font-weight:700}
.orbit{position:absolute;left:50%;top:44%;width:730px;height:450px;border:2px dashed #A5A087;border-radius:50%;transform:translate(-50%,-50%) rotate(-15deg)}
.orbit.second{width:960px;height:590px;transform:translate(-50%,-50%) rotate(24deg);border-color:#CBA989}
.sat{position:absolute;width:240px;height:112px;padding:16px 20px;border-radius:18px;border:2px solid #D2C6AE;background:#FFFDF7;display:flex;flex-direction:column;justify-content:center;gap:8px;box-shadow:0 12px 28px #483C2B17;animation:float 4s ease-in-out infinite}
.sat b{font-size:22px;color:var(--terra);letter-spacing:1.5px}
.sat span{font-size:17px;color:#63685A;font-weight:500}
.sat0{left:9%;top:16%}
.sat1{right:9%;top:18%;animation-delay:.8s}
.sat2{left:10%;bottom:18%;animation-delay:1.4s}
.sat3{right:9%;bottom:16%;animation-delay:2s}
.hub-foot{position:absolute;bottom:59px;left:0;right:0;text-align:center;color:#747260;letter-spacing:2px;font-size:14px;font-weight:700}
`;
function page(sec){return '<!doctype html><html><head><meta charset="utf-8"><style>'+css+'</style></head><body><div class="deck">'+sec[3].map((s,i)=>scene(s,sec,i)).join("")+'</div><script>let a=document.querySelectorAll(".scene");a[0].classList.add("active");setTimeout(()=>{a[0].classList.remove("active");a[1].classList.add("active")},'+SLOT+');</script></body></html>';}
function scene(s,sec,i){return '<section class="scene"><div class="inside"><header><div class="brand"><b>T</b> TELL <i>/</i> VISUAL FIELD GUIDE</div><label>'+e(sec[1])+' · '+e(sec[0].slice(0,2))+'</label></header><main><div class="visual">'+vis(s)+'</div><aside><div class="tag">◦ &nbsp; '+e(s[1])+'</div><h1>'+e(s[2])+'</h1><p>'+e(s[3])+'</p><ul>'+s[4].map((x,j)=>'<li><i class="b'+j+'"></i>'+e(x)+'</li>').join("")+'</ul><div class="meta">✳ &nbsp; '+e(sec[2])+'</div></aside></main><footer><span>OPEN SOURCE PROGRAMMING LANGUAGE</span><div><i></i></div><b>0'+(i+1)+' <small>/ 02</small></b></footer></div></section>';}
function vis(s){if(s[0]==="code")return '<div class="codevis"><div class="bar"><i></i><i></i><i></i><b>'+e(s[7])+'</b><small>TELL SOURCE</small></div><div class="code">'+s[5].split("\n").map((l,i)=>'<div><em>'+String(i+1).padStart(2,"0")+'</em><span>'+e(l)+'</span></div>').join("")+'</div><div class="output"><small>● &nbsp; RUNTIME OUTPUT <b>SUCCESS</b></small><strong>'+e(s[6])+'</strong></div><div class="chips">'+s[8].map(x=>'<i>'+e(x)+'</i>').join("")+'</div></div>';if(s[0]==="compare")return '<div class="compare"><div class="compare-card"><header>'+e(s[8])+'</header><pre>'+e(s[5])+'</pre><small>SOURCE FORM</small></div><div class="arrow">→</div><div class="compare-card good"><header>'+e(s[9])+'</header><pre>'+e(s[6])+'</pre><small>TELL SOURCE</small></div><div class="compare-note">SAME TASK · A MORE CONVERSATIONAL SHAPE</div></div>';if(s[0]==="flow")return '<div class="flow"><div class="cap">THE PATH <b>FROM SOURCE TO RESULT</b></div><div class="nodes">'+s[5].map((n,i)=>'<div class="node n'+i+'"><label>'+e(n[0])+'</label><b>'+e(n[1])+'</b><span>'+e(n[2])+'</span></div>').join('<i class="arrow">→</i>')+'</div><div class="flow-foot"><span></span> STEP BY STEP · TRACEABLE · TESTABLE</div></div>';if(s[0]==="stack")return '<div class="stack"><div class="cap">IMPLEMENTATION MAP <b>BOUNDARIES INCLUDED</b></div><div class="layers">'+s[5].map((n,i)=>'<div class="layer l'+i+'"><label>0'+(i+1)+'</label><div><b>'+e(n[0])+'</b><span>'+e(n[1])+'</span></div><i></i></div>').join('<div class="down">↓</div>')+'</div><div class="stack-foot">'+e(s[6]||"ONE PROJECT · CLEAR COMPONENT ROLES")+'</div></div>';if(s[0]==="hub")return '<div class="hub"><div class="orbit"></div><div class="orbit second"></div><div class="core"><b>'+e(s[5])+'</b><small>CORE RUNTIME</small></div>'+s[6].map((n,i)=>'<div class="sat sat'+i+'"><b>'+e(n[0])+'</b><span>'+e(n[1])+'</span></div>').join("")+'<div class="hub-foot">RELATED TOOLS · DISTINCT RESPONSIBILITIES</div></div>';return cards(s[5]);}
async function render(sec,browser){const ctx=await browser.newContext({viewport:{width:W,height:H},screen:{width:W,height:H},deviceScaleFactor:1,colorScheme:"dark",recordVideo:{dir:TMP,size:{width:W,height:H}}});const p=await ctx.newPage(),v=p.video();await p.setContent(page(sec));await p.evaluate(()=>document.fonts.ready);await p.waitForTimeout(TOTAL);await ctx.close();const webm=path.join(TMP,sec[0]+".webm");await v.saveAs(webm);const mp4=path.join(OUT,sec[0]+".mp4");execFileSync("ffmpeg",["-hide_banner","-loglevel","error","-y","-i",webm,"-vf","fps=25,scale=2560:1440:flags=lanczos,format=yuv420p","-c:v","libx264","-preset","medium","-crf","19","-r","25","-fps_mode","cfr","-movflags","+faststart",mp4]);const q=execFileSync("ffprobe",["-v","error","-select_streams","v:0","-show_entries","stream=width,height,avg_frame_rate","-of","default=noprint_wrappers=1",mp4],{encoding:"utf8"});if(!q.includes("width=2560")||!q.includes("height=1440")||!q.includes("avg_frame_rate=25/1"))throw Error("Invalid MP4 "+sec[0]+": "+q);fs.rmSync(webm,{force:true});console.log("Rendered "+sec[0]+": "+q.trim().replace(/\n/g," · "));}
async function main(){fs.mkdirSync(OUT,{recursive:true});fs.rmSync(TMP,{recursive:true,force:true});fs.mkdirSync(TMP,{recursive:true});const browser=await chromium.launch({headless:true,args:["--no-sandbox","--disable-dev-shm-usage"]});try{for(const s of D){console.log("==> Graphical explainer: "+s[0]);await render(s,browser);}}finally{await browser.close();fs.rmSync(TMP,{recursive:true,force:true});}console.log("Rendered all "+D.length+" graphical README demos.");}
main().catch(err=>{console.error(err);process.exitCode=1;});
