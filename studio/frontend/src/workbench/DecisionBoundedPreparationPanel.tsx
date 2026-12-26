// [INPUT]: 明确选中的已审 schema7 准备包、当前工作区与真实原生桥。
// [OUTPUT]: 原审阅与独立一次 Task2 CAS、冷查冻结包，明确转入原同意面板。
// [POS]: 不调用认证、模型或 Host；新进程冷查不启用后续动作。
// [PROTOCOL]: Update this header on change, then check AGENTS.md
// Author: fxbin
import {useEffect,useRef,useState} from "react";
import {desktop} from "../desktop/client";
import type {NativeBoundedPreparationView} from "../desktop/types";

const maxBytes=512*1024;
const bounded=(s:string)=>s.length>0 && new TextEncoder().encode(s).length<=maxBytes;
const digest=(s:string)=>/^sha256:[a-f0-9]{64}$/.test(s);

/** 只显示实际 App 的两个修订回执；畸形或非原工作区的回执不用于准备。 */
function valid(v:NativeBoundedPreparationView,workspace:string):boolean {
  return v?.version===3 && v.workspace===workspace && v.goal_revision===1 &&
    !!v.task_id && !!v.goal_id && !!v.workflow_id && digest(v.review_digest) &&
    digest(v.provider_review_digest) && !!v.provider_model && typeof v.cold_only==="boolean" &&
    (v.state==="reviewed" && v.task_revision===1 && !v.bundle_json && !v.launch_review_digest && !v.cold_only ||
     v.state==="prepared" && v.task_revision===2 && typeof v.bundle_json==="string" && bounded(v.bundle_json) &&
       typeof v.launch_review_digest==="string" && digest(v.launch_review_digest));
}

/** 接受既有审阅包；准备及转入同意面板是分开的显式动作。 */
export default function DecisionBoundedPreparationPanel({workspace,onUse,disabled}:{workspace:string,onUse:(bundle:string)=>void,disabled:boolean}) {
  const [packet,setPacket]=useState("");
  const [view,setView]=useState<NativeBoundedPreparationView|null>(null);
  const [busy,setBusy]=useState(false);
  const [notice,setNotice]=useState("");
  const [failed,setFailed]=useState(false);
  const mounted=useRef(false);
  const pending=useRef<symbol|null>(null);
  const reviewed=useRef("");
  const attempts=useRef(new Set<string>());
  const selected=useRef<NativeBoundedPreparationView|null>(null);

  useEffect(()=>{mounted.current=true;return()=>{mounted.current=false;pending.current=null;};},[workspace]);

  const replace=(value:string)=>{
    if(pending.current)return;
    setPacket(value);setView(null);selected.current=null;reviewed.current="";setNotice("");setFailed(false);
  };
  const importFile=async(file:File|undefined)=>{
    if(!file || disabled || pending.current)return;
    if(file.size>maxBytes){setNotice("准备包超过 512 KiB。");setFailed(true);return;}
    const token=Symbol();pending.current=token;setBusy(true);
    try{
      const raw=await file.text();
      if(mounted.current && pending.current===token){
        pending.current=null;
        if(bounded(raw))replace(raw);else{setNotice("准备包无效。");setFailed(true);}
      }
    }catch{if(mounted.current && pending.current===token){setNotice("无法读取明确选择的准备包。");setFailed(true);}}
    finally{if(mounted.current && (pending.current===token || pending.current===null)){pending.current=null;setBusy(false);}}
  };
  const exact=reviewed.current===packet;
  const canReview=bounded(packet) && !attempts.current.has(packet);
  const canPrepare=exact && view?.state==="reviewed" && !attempts.current.has(packet);
  const operation=async(kind:"review"|"prepare"|"read")=>{
    if(disabled || pending.current || !bounded(packet) || kind==="review"&&!canReview || kind==="prepare"&&!canPrepare)return;
    const token=Symbol(),raw=packet,prior=selected.current;
    if(kind==="prepare")attempts.current.add(raw);
    pending.current=token;setBusy(true);setNotice("");setFailed(false);
    try{
      const req={workspace,packet_json:raw};
      const result=kind==="review"?await desktop.reviewNativeBoundedPreparation(req):
        kind==="prepare"?await desktop.prepareNativeBoundedTask({...req,review_digest:prior!.review_digest}):
        await desktop.readNativeBoundedPreparation(req);
      if(!mounted.current || pending.current!==token)return;
      if(!valid(result,workspace) || kind==="review"&&result.state!=="reviewed" || kind!=="review"&&result.state!=="prepared" ||
        prior && (prior.review_digest!==result.review_digest || prior.task_id!==result.task_id || prior.goal_id!==result.goal_id ||
        prior.workflow_id!==result.workflow_id || prior.provider_review_digest!==result.provider_review_digest ||
        prior.state==="prepared" && (prior.launch_review_digest!==result.launch_review_digest || prior.bundle_json!==result.bundle_json))){
        throw new Error("unconfirmed preparation receipt");
      }
      reviewed.current=raw;selected.current=result;setView(result);
    }catch{
      if(mounted.current && pending.current===token){
        reviewed.current="";setView(null);setNotice("本次回执无法确认。若已提交准备，只能冷查原包，不重复提交。");setFailed(true);
      }
    }finally{if(mounted.current && pending.current===token){pending.current=null;setBusy(false);}}
  };
  const locked=disabled||busy;
  return <details className="wb-task-disclosure">
    <summary>从原已审计划准备限定 Task（不运行）</summary>
    <p>仅使用明确的既有合成 Task1 / Goal1、已审交接和实际准入 Provider 的非密钥准备包。先核对原计划，再明确提交一次 Task2；不创建 Goal、Host、不调用模型或认证。</p>
    <label><span>选择原已审准备包 JSON</span><input type="file" accept=".json,application/json" disabled={locked} onChange={e=>{const f=e.currentTarget.files?.[0];e.currentTarget.value="";void importFile(f);}}/></label>
    <label><span>准备包 JSON</span><textarea rows={4} spellCheck={false} autoComplete="off" value={packet} disabled={locked} onChange={e=>replace(e.currentTarget.value)}/></label>
    <button type="button" className="wb-secondary" disabled={locked||!canReview} onClick={()=>void operation("review")}>只读复核原 Task1 计划</button>
    <button type="button" className="wb-secondary" disabled={locked||!bounded(packet)} onClick={()=>void operation("read")}>冷查已准备的 Task2（不重试）</button>
    {view&&exact&&<section aria-label="原限定任务准备回执">
      <p>Task：{view.task_id} / 修订 {view.task_revision}；Goal：{view.goal_id} / 修订 {view.goal_revision}</p>
      <p>Workflow：{view.workflow_id}</p><p>Provider：{view.provider_model}；已审摘要：{view.provider_review_digest}</p>
      <p>准备审阅：{view.review_digest}</p>
      {view.state==="reviewed"&&<button type="button" className="wb-secondary" disabled={locked||!canPrepare} onClick={()=>void operation("prepare")}>确认本次精确审阅并准备 Task2（一次，不运行）</button>}
      {view.state==="prepared"&&<>
        <p>Task2 已冷核；未签发同意，未运行。启动审阅：{view.launch_review_digest}</p>
        <label><span>原冻结启动包（请保存原正文供后续冷查）</span><textarea rows={4} readOnly value={view.bundle_json}/></label>
        {view.cold_only?<p role="status">本进程只冷查历史准备，不恢复 Host 准备或授权。可复制原冻结包用于原 Host 冷查。</p>:
          <button type="button" className="wb-secondary" disabled={locked} onClick={()=>onUse(view.bundle_json!)}>带入原冻结启动包（不准备 Host）</button>}
      </>}
    </section>}
    {busy&&<p role="status">正在核对原限定任务。</p>}
    {notice&&<p role={failed?"alert":"status"}>{notice}</p>}
  </details>;
}
