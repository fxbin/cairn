// [INPUT]: 明确原宿主定位和原冻结包。
// [OUTPUT]: 专属人工报告与显式一次 Task 完成请求；未知回执只冷核。
// [POS]: 无通用完成、目标推进、Memory 或真实运行入口。
// [PROTOCOL]: Update this header on change, then check AGENTS.md
// Author: fxbin
import {useEffect,useRef,useState} from "react";
import {desktop} from "../desktop/client";
import type {NativeBoundedAcceptanceView} from "../desktop/types";
import {validReportShape} from "./DecisionThroughReviewAcceptancePanel";
import {WorkflowVerificationSummary} from "./WorkflowVerificationSummary";
import type {Anchors} from "./DecisionBoundedRunPanel";

const record=(v:unknown):v is Record<string,unknown>=>!!v&&typeof v==="object"&&!Array.isArray(v);
const digest=(s:unknown):s is string=>typeof s==="string"&&/^sha256:[0-9a-f]{64}$/.test(s)&&!/^sha256:0+$/.test(s);
const hash=(s:unknown):s is string=>typeof s==="string"&&/^[0-9a-f]{64}$/.test(s)&&!/^0+$/.test(s);
export function validBoundedAcceptance(v:unknown,a:Anchors):v is NativeBoundedAcceptanceView {
  if(!record(v)||v.version!==3||!Object.entries(a).every(([k,x])=>v[k]===x)||v.goal_revision!==1||
    !digest(v.review_digest)||!digest(v.grant_digest)||!Array.isArray(v.grant_event_hashes)||v.grant_event_hashes.length!==2||!v.grant_event_hashes.every(hash)||v.grant_event_hashes[0]===v.grant_event_hashes[1]||
    v.workflow_head_sequence!==29||!hash(v.workflow_head_hash)||!record(v.report_ref)||!digest(v.report_ref.sha256)||typeof v.report_ref.bytes!=="number"||!Number.isSafeInteger(v.report_ref.bytes)||v.report_ref.bytes<=0||v.report_ref.media_type!=="application/json"||
    !validReportShape(v.report)||typeof v.acceptance_attempted!=="boolean"||v.goal_advanced!==false||v.workflow_finished!==false)return false;
  return v.state==="waiting_human"?v.task_revision===3&&v.human_accepted===false&&v.task_completed===false&&v.task_digest===undefined:
    v.state==="completed"&&v.task_revision===4&&v.human_accepted===true&&v.task_completed===true&&digest(v.task_digest);
}

/** 仅单独明确冷核报告后提供原 Task3 完成按钮；丢失提交回执不再重发。 */
export default function DecisionBoundedAcceptancePanel({bundle,anchors,disabled}:{bundle:string;anchors:Anchors;disabled:boolean}) {
  const [view,setView]=useState<NativeBoundedAcceptanceView|null>(null);
  const [busy,setBusy]=useState(false);
  const [notice,setNotice]=useState("");
  const [failed,setFailed]=useState(false);
  const active=useRef(true),inFlight=useRef(false),attempted=useRef(false);
  useEffect(()=>{active.current=true;return()=>{active.current=false;};},[]);
  const valid=view&&validBoundedAcceptance(view,anchors);
  const canAccept=valid&&view!.state==="waiting_human"&&!view!.acceptance_attempted&&!attempted.current&&!busy&&!disabled;
  const act=async(commit:boolean)=>{
    if(inFlight.current||disabled||commit&&!canAccept)return;
    if(commit)attempted.current=true;
    setBusy(true);inFlight.current=true;setNotice("");setFailed(false);
    const req={workspace:anchors.workspace,bundle_json:bundle,host_id:anchors.host_id};
    try{
      const r=commit?await desktop.acceptNativeBoundedTask({...req,task_id:anchors.task_id,review_digest:view!.review_digest,accept_and_complete:true}):await desktop.readNativeBoundedAcceptance(req);
      if(!active.current)return;
      if(!validBoundedAcceptance(r,anchors)||commit&&(r.state!=="completed"||r.review_digest!==view!.review_digest||r.grant_digest!==view!.grant_digest||r.workflow_head_hash!==view!.workflow_head_hash))throw new Error("unknown receipt");
      setView(r);
    }catch{if(active.current){setView(null);setFailed(true);setNotice("专属报告或完成回执未确认。只允许重新冷核同一原任务，不重复提交。");}}
    finally{if(active.current){setBusy(false);inFlight.current=false;}}
  };
  return <section aria-label="限定团队独立人工验收">
    <h3>独立人工验收</h3>
    <button className="wb-secondary" type="button" disabled={busy||disabled} onClick={()=>void act(false)}>冷核原关闭宿主的专属人工报告或已完成回执</button>
    {notice&&<p role={failed?"alert":"status"}>{notice}</p>}
    {valid&&<>
      <p>{view!.state==="completed"?"已确认原任务由 Task3 完成至 Task4。":"原任务仍待人工验收。"} 目标不推进、工作流不结束。</p>
      <p>原报告 <code>{view!.report_ref.sha256}</code>；审阅 <code>{view!.review_digest}</code>。</p>
      <WorkflowVerificationSummary report={view!.report}/>
      {canAccept&&<button className="wb-secondary" type="button" onClick={()=>void act(true)}>明确接受此报告并仅完成原任务</button>}
    </>}
  </section>;
}
