// [INPUT]: 明确原冻结包、原同进程审阅、原 Host 定位和用户单次操作。
// [OUTPUT]: 分开显示启动/停止尝试和持久冷核回执；只在完整证据时显示待验收。
// [POS]: 不重建授权、不自动重试、不接普通控制；离开页面不代替应用级取消。
// [PROTOCOL]: Update this header on change, then check AGENTS.md
// Author: fxbin

import {useEffect,useRef,useState} from "react";
import {desktop} from "../desktop/client";
import type {BoundedConsentView,NativeBoundedRunAck,NativeBoundedRunView} from "../desktop/types";
import DecisionBoundedAcceptancePanel from "./DecisionBoundedAcceptancePanel";
import {validBoundedConsentView} from "./DecisionBoundedConsentSummary";

const record=(v:unknown):v is Record<string,unknown>=>!!v&&typeof v==="object"&&!Array.isArray(v);
const digest=(v:unknown):v is string=>typeof v==="string"&&/^sha256:[0-9a-f]{64}$/.test(v)&&!/^sha256:0+$/.test(v);
const hash=(v:unknown):v is string=>typeof v==="string"&&/^[0-9a-f]{64}$/.test(v)&&!/^0+$/.test(v);
const host=(v:unknown):v is string=>typeof v==="string"&&/^[0-9a-f]{32}$/.test(v)&&!/^0+$/.test(v);
export type Anchors={workspace:string;host_id:string;workflow_id:string;task_id:string;goal_id:string;launch_review_digest:string};

/** 从用户明确冻结包提取显示坐标；实际有效性仍由 App 核验。 */
export function boundedRunAnchors(workspace:string,bundle:string,hostID:string):Anchors|null {
  if(!host(hostID)||!bundle||new TextEncoder().encode(bundle).length>512*1024)return null;
  try{
    const b=JSON.parse(bundle);
    if(!record(b)||b.version!==3||b.workspace!==workspace||typeof b.launch_review_json!=="string")return null;
    const l=JSON.parse(b.launch_review_json);
    if(!record(l)||l.version!==3||!digest(l.digest)||!record(l.prepared)||!record(l.prepared.identity))return null;
    const p=l.prepared,i=p.identity as Record<string,unknown>;
    const wid=p.workflow_id,task=i.task_id,goal=i.goal_id;
    const prefix="wf_task_parallel_v2_decision_through_review_bounded_v3_";
    if(typeof wid!=="string"||!wid.startsWith(prefix)||!hash(wid.slice(prefix.length))||
      typeof task!=="string"||!/^task_[a-zA-Z0-9_-]{1,128}$/.test(task)||typeof goal!=="string"||!/^task_[a-zA-Z0-9_-]{1,128}$/.test(goal)||task===goal)return null;
    return {workspace,host_id:hostID,workflow_id:wid,task_id:task,goal_id:goal,launch_review_digest:l.digest};
  }catch{return null;}
}

const same=(v:Record<string,unknown>,a:Anchors)=>Object.entries(a).every(([k,val])=>v[k]===val);
const anchor=(v:unknown,first:boolean)=>record(v)&&Number.isSafeInteger(v.seq)&& (first?v.seq===1:typeof v.seq==="number"&&v.seq>1)&&hash(v.event_hash);
const ref=(v:unknown)=>record(v)&&digest(v.sha256)&&typeof v.bytes==="number"&&Number.isSafeInteger(v.bytes)&&v.bytes>0&&typeof v.media_type==="string"&&v.media_type.length>0;

/** 不接受畸形或异位冷核回执；没有完整 App 证据只能显示宿主标记。 */
export function validBoundedRunView(v:unknown,a:Anchors):v is NativeBoundedRunView {
  if(!record(v)||v.version!==3||!same(v,a)||![v.stop_request_recorded,v.close_recorded,v.local_start_attempted,v.local_callback_active,v.local_stop_available].every(x=>typeof x==="boolean")||
     v.local_callback_active&&!v.local_start_attempted||v.local_stop_available&&(!v.local_callback_active||v.close_recorded||v.stop_request_recorded))return false;
  const evidence=["grant_digest","grant_event_hashes","workflow_head_sequence","workflow_head_hash","verified_runs","actual_model_requests","report_ref"];
  if(v.state==="host_receipt_only")return evidence.every(k=>v[k]===undefined);
  if(v.state!=="waiting_human"||!v.close_recorded||v.stop_request_recorded||v.local_stop_available||!digest(v.grant_digest)||
    !Array.isArray(v.grant_event_hashes)||v.grant_event_hashes.length!==2||!v.grant_event_hashes.every(hash)||v.grant_event_hashes[0]===v.grant_event_hashes[1]||
    v.workflow_head_sequence!==29||!hash(v.workflow_head_hash)||v.actual_model_requests!==6||!ref(v.report_ref)||!Array.isArray(v.verified_runs)||v.verified_runs.length!==5)return false;
  const roles=["research-a","research-b","worker","program","review"],counts=[1,1,2,0,2];
  const seen=new Set<string>();
  return v.verified_runs.every((r,i)=>{
    if(!record(r)||r.step_id!==roles[i]||typeof r.run_id!=="string"||!r.run_id||seen.has(r.run_id)||r.model_requests!==counts[i]||r.physical_requests!==counts[i]||
      !anchor(r.creation_anchor,true)||!anchor(r.run_head,false)||!ref(r.output_ref))return false;
    seen.add(r.run_id);return true;
  });
}

function validAck(v:NativeBoundedRunAck,a:Anchors,state:string):boolean {
  return record(v)&&v.workspace===a.workspace&&v.host_id===a.host_id&&v.workflow_id===a.workflow_id&&v.task_id===a.task_id&&v.state===state;
}

/** 原授权签发与运行单独操作。任何未知提交只允许重新冷核，不自动重发。 */
export default function DecisionBoundedRunPanel({workspace,bundle,consent,disabled,onColdLocate}:{workspace:string;bundle:string;consent:BoundedConsentView|null;disabled:boolean;onColdLocate:(selected:boolean)=>void}) {
  const [locator,setLocator]=useState("");
  const [status,setStatus]=useState<NativeBoundedRunView|null>(null);
  const [busy,setBusy]=useState<"read"|"start"|"stop"|null>(null);
  const [notice,setNotice]=useState("");
  const [failed,setFailed]=useState(false);
  const current=useRef(true);
  const inFlight=useRef(false);
  const attempts=useRef(new Set<string>());
  useEffect(()=>{current.current=true;return()=>{current.current=false;};},[]);
  // 对已确认同进程原 Host 不接受另一个定位替代。
  const selected=validBoundedConsentView(consent,workspace)&&consent.host_id?consent:null;
  const hostID=selected?.host_id||locator;
  const a=boundedRunAnchors(workspace,bundle,hostID);
  const usable=!!a&&!disabled&&!busy&&!inFlight.current;
  const startKey="start:"+hostID,stopKey="stop:"+hostID;
  const exactStatus=!!status&&!!a&&validBoundedRunView(status,a);
  const canStart=usable&&exactStatus&&status!.state==="host_receipt_only"&&!status!.stop_request_recorded&&!status!.close_recorded&&!status!.local_start_attempted&&
    selected?.state==="issued"&&!selected.start_attempted&&selected.host_id===hostID&&selected.workflow_id===a!.workflow_id&&selected.task_id===a!.task_id&&
    selected.goal_id===a!.goal_id&&selected.launch_review_digest===a!.launch_review_digest&&!!selected.challenge_id&&!!selected.review_digest&&digest(selected.grant_digest)&&!!selected.expires_at&&Date.parse(selected.expires_at)>Date.now()&&!attempts.current.has(startKey);
  const canStop=usable&&exactStatus&&status!.local_stop_available&&!attempts.current.has(stopKey);
  const operate=async(kind:"read"|"start"|"stop")=>{
    if(!usable||!a||kind==="start"&&!canStart||kind==="stop"&&!canStop)return;
    if(kind!=="read")attempts.current.add(kind==="start"?startKey:stopKey);
    inFlight.current=true;setBusy(kind);setNotice("");setFailed(false);
    const req={workspace,bundle_json:bundle,host_id:hostID};
    try{
      if(kind==="read"){
        const r=await desktop.readNativeBoundedRun(req);
        if(!current.current)return;
        if(!validBoundedRunView(r,a))throw new Error("invalid cold receipt");
        setStatus(r);
      }else{
        const r=kind==="start"?await desktop.startNativeBoundedRun({...req,challenge_id:selected!.challenge_id!,review_digest:selected!.review_digest!,grant_digest:selected!.grant_digest!}):await desktop.stopNativeBoundedRun(req);
        if(!current.current)return;
        if(!validAck(r,a,kind==="start"?"attempt_registered":"stop_requested"))throw new Error("unknown receipt");
        setStatus(null);
        setNotice(kind==="start"?"已登记一次启动尝试。未确认实际运行；请显式冷查原宿主。":"原停止请求已记录，不代表任务已停止；请显式冷查原宿主。");
      }
    }catch{
      if(current.current){setStatus(null);setFailed(true);setNotice("本次回执未确认。只允许重新冷查同一原宿主，不重试启动或停止。");}
    }finally{if(current.current){setBusy(null);inFlight.current=false;}}
  };
  return <section aria-label="限定团队运行与冷核">
    <h3>独立运行与冷核</h3>
    <p>只有同进程已签发的原授权可以由下一次明确点击启动。重启后填写原 Host 标识只冷查，不能恢复授权或接管。</p>
    <label>原 Host 标识<input value={hostID} disabled={!!selected||!!busy||disabled} spellCheck={false} autoComplete="off" onChange={ev=>{const x=ev.currentTarget.value;setLocator(x);setStatus(null);setNotice("");onColdLocate(x.length>0);}}/></label>
    <button type="button" className="wb-secondary" disabled={!usable} onClick={()=>void operate("read")}>冷查原宿主与执行证据</button>
    {canStart&&<button type="button" className="wb-secondary" onClick={()=>void operate("start")}>明确启动一次已签发的限定团队任务</button>}
    {canStop&&<button type="button" className="wb-secondary" onClick={()=>void operate("stop")}>停止本进程原启动尝试</button>}
    {busy&&<p role="status">正在核对本次原宿主回执。</p>}
    {notice&&<p role={failed?"alert":"status"}>{notice}</p>}
    {exactStatus&&<section aria-label="原宿主核对">
      <p>任务 <code>{status!.task_id}</code>；工作流 <code>{status!.workflow_id}</code>。</p>
      <p>停止请求标记：{status!.stop_request_recorded?"已记录":"未观察到"}；关闭标记：{status!.close_recorded?"已记录":"未观察到"}。标记缺失不表示进程仍存活。</p>
      <p>本进程启动尝试：{status!.local_start_attempted?"已登记":"无本进程登记"}；回调：{status!.local_callback_active?"本进程尚未返回":"无本进程待返回回调"}。</p>
      {status!.state==="waiting_human"?<><h4>已冷核执行证据，待独立人工验收</h4><p>原链头 {status!.workflow_head_sequence} / <code>{status!.workflow_head_hash}</code>；已核验五个 Run 和六次模型请求。</p>
       <p>两个授权槽消费事件与实际工具/Run 证据已分别核对。报告 <code>{status!.report_ref!.sha256}</code>；未完成 Task、未推进 Goal。</p>
       <ul>{status!.verified_runs!.map(r=><li key={r.run_id}>{r.step_id}：<code>{r.run_id}</code> / 链头 {r.run_head.seq} <code>{r.run_head.event_hash}</code></li>)}</ul></>:
       <p>当前仅有原宿主回执，尚无可确认的完整执行证据。不据此宣布工具成功、任务完成或人工验收。</p>}
    </section>}
    {a&&<DecisionBoundedAcceptancePanel key={hostID} bundle={bundle} anchors={a} disabled={disabled||!!busy}/>}
  </section>;
}
