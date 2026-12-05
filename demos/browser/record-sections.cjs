#!/usr/bin/env node
"use strict";
const fs = require("node:fs");
const path = require("node:path");
const { execFileSync } = require("node:child_process");
const { chromium } = require("playwright");

const ROOT = path.resolve(__dirname, "../..");
const OUT = path.join(ROOT, "assets/demos");
const TMP = path.join(ROOT, ".demo-browser-tmp");
const OWNER = "KernelGhost-gif", REPO = "Tell-Code";
const SHA = process.env.GITHUB_SHA || "main";
const W = 2560, H = 1440;
const repo = "https://github.com/" + OWNER + "/" + REPO;
const blob = (p) => repo + "/blob/" + SHA + "/" + p;
const tree = (p) => repo + "/tree/" + SHA + "/" + p;

const sections = [
  { id:"02-why-tell", scenes:[
    {url:blob("README.md#why-tell"),scroll:0.08},
    {url:blob("examples/hello.tell"),scroll:0}
  ]},
  { id:"05-what-you-get", scenes:[
    {url:blob("docs/COLLECTIONS.md"),scroll:0.12},
    {url:blob("docs/OBJECTS_AND_CLASSES.md"),scroll:0.2},
    {url:blob("docs/STANDARD_LIBRARY.md"),scroll:0.12}
  ]},
  { id:"06-how-it-works", scenes:[
    {url:blob("docs/ARCHITECTURE.md"),scroll:0.08},
    {url:blob("docs/EXECUTION_ENGINES.md"),scroll:0.18},
    {url:blob("docs/GRAMMAR_V1.ebnf"),scroll:0.1}
  ]},
  { id:"07-the-wider-tell-toolchain", scenes:[
    {url:blob("studio/README.md"),scroll:0.08},
    {url:blob("TellC/README.md"),scroll:0.08},
    {url:tree("native"),scroll:0}
  ]},
  { id:"08-examples-worth-opening", scenes:[
    {url:tree("examples"),scroll:0},
    {url:blob("examples/factorial.tell"),scroll:0},
    {url:blob("examples/sets.tell"),scroll:0.18},
    {url:blob("examples/tuples.tell"),scroll:0.1}
  ]},
  { id:"09-documentation", scenes:[
    {url:tree("docs"),scroll:0},
    {url:blob("docs/LANGUAGE_SPECIFICATION.md"),scroll:0.08},
    {url:blob("docs/CLI_REFERENCE.md"),scroll:0.12}
  ]},
  { id:"11-project-status", scenes:[
    {url:repo+"/actions/workflows/native.yml?query=branch%3Amain",scroll:0},
    {url:repo+"/actions/workflows/studio.yml?query=branch%3Amain",scroll:0},
    {url:repo+"/commits/main",scroll:0}
  ]},
  { id:"12-contributing", scenes:[
    {url:repo+"/issues",scroll:0},
    {url:repo+"/pulls",scroll:0},
    {url:blob("docs/ENGINEERING_AUDIT.md"),scroll:0.1}
  ]},
  { id:"13-license", scenes:[
    {url:blob("LICENSE"),scroll:0},
    {url:blob("THIRD_PARTY_NOTICES.txt"),scroll:0.1}
  ]}
];

async function showScene(page, scene) {
  const response = await page.goto(scene.url,{waitUntil:"domcontentloaded",timeout:60000});
  if (response && response.status() >= 400) throw new Error("HTTP "+response.status()+" at "+scene.url);
  await page.locator("body").waitFor({state:"visible",timeout:30000});
  await page.waitForTimeout(2200);
  await page.evaluate((f)=>{
    const max=Math.max(0,document.documentElement.scrollHeight-window.innerHeight);
    window.scrollTo({top:Math.round(max*f),behavior:"instant"});
  },scene.scroll||0);
  await page.waitForTimeout(1800);
}

async function main() {
  fs.mkdirSync(OUT,{recursive:true});
  fs.rmSync(TMP,{recursive:true,force:true});
  fs.mkdirSync(TMP,{recursive:true});
  const browser=await chromium.launch({headless:true,args:["--no-sandbox","--disable-dev-shm-usage"]});
  try {
    for (const section of sections) {
      console.log("==> Browser walkthrough: "+section.id);
      const context=await browser.newContext({
        viewport:{width:W,height:H},screen:{width:W,height:H},deviceScaleFactor:1,
        colorScheme:"dark",ignoreHTTPSErrors:true,
        recordVideo:{dir:TMP,size:{width:W,height:H}}
      });
      const page=await context.newPage();
      const video=page.video();
      try { for (const scene of section.scenes) await showScene(page,scene); }
      finally { await context.close(); }
      const webm=path.join(TMP,section.id+".webm");
      await video.saveAs(webm);
      const mp4=path.join(OUT,section.id+".mp4");
      execFileSync("ffmpeg",[
        "-hide_banner","-loglevel","error","-y","-i",webm,
        "-vf","fps=25,scale=2560:1440:flags=lanczos,format=yuv420p",
        "-c:v","libx264","-preset","medium","-crf","21","-movflags","+faststart",mp4
      ]);
      if (!fs.statSync(mp4).size) throw new Error("Empty video: "+mp4);
      console.log("Saved "+mp4);
    }
  } finally {
    await browser.close();
    fs.rmSync(TMP,{recursive:true,force:true});
  }
}
main().catch((error)=>{console.error(error);process.exitCode=1;});
