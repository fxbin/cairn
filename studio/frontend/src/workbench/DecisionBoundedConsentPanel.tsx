// [INPUT]: 用户明确选择的 schema7 非密钥冻结启动包与可信原生 App 桥。
// [OUTPUT]: 独立审阅、实际原生同意请求、取消、撤销及显式回执查询。
// [POS]: 同意清单不启动；专属运行与验收由独立面板显式处理，不接普通控制、不提交认证布尔值。
// [PROTOCOL]: Update this header on change, then check AGENTS.md
// Author: fxbin
import {useEffect,useRef,useState} from "react";
import {desktop} from "../desktop/client";
import type {BoundedConsentView,NativeBoundedConsentChoiceRequest} from "../desktop/types";
import DecisionBoundedPreparationPanel from "./DecisionBoundedPreparationPanel";
import DecisionBoundedRunPanel from "./DecisionBoundedRunPanel";
import DecisionBoundedConsentSummary,{validBoundedConsentView} from "./DecisionBoundedConsentSummary";

const maxBundleBytes=512*1024;
const bounded=(value:string)=>value.length>0 && new TextEncoder().encode(value).length<=maxBundleBytes;

/** 只将已核实挑战映射为原生请求定位；不产生同意或外部 Host 标识。 */
function choice(view:BoundedConsentView|null):NativeBoundedConsentChoiceRequest|null {
  return view?.challenge_id && view.review_digest
    ? {workspace:view.workspace,challenge_id:view.challenge_id,review_digest:view.review_digest}:null;
}

/** 同一原生审阅身份用于拒绝异步迟回和不同 Host 的替代回执。 */
function sameChoice(previous:BoundedConsentView,next:BoundedConsentView):boolean {
  return previous.workspace===next.workspace && previous.challenge_id===next.challenge_id &&
    previous.review_digest===next.review_digest && previous.host_id===next.host_id &&
    previous.workflow_id===next.workflow_id && previous.task_id===next.task_id &&
    previous.launch_review_digest===next.launch_review_digest && previous.host_launch_sha256===next.host_launch_sha256;
}

type Operation="read"|"prepare"|"request"|"cancel"|"revoke"|"import";

/** 只在可信原生桥实际可用后显示独立清单；任何未知回执只能显式重读，不能重新签发。 */
export default function DecisionBoundedConsentPanel({workspace}:{workspace:string}) {
  const [available,setAvailable]=useState(false);
  const [bundle,setBundle]=useState("");
  const [view,setView]=useState<BoundedConsentView|null>(null);
  const [busy,setBusy]=useState<Operation|null>(null);
  const [notice,setNotice]=useState("");
  const [failed,setFailed]=useState(false);
  const [clock,setClock]=useState(Date.now());
  const [coldLocated,setColdLocated]=useState(false);
  const generation=useRef(0);
  const mounted=useRef(false);
  const operation=useRef<symbol|null>(null);
  const selected=useRef<BoundedConsentView|null>(null);
  const reviewedBundle=useRef("");
  const attempted=useRef(new Set<string>());

  useEffect(()=>{
    mounted.current=true;
    let current=true;
    void desktop.boundedConsentAvailable().then(v=>{if(current)setAvailable(v===true);},()=>{if(current)setAvailable(false);});
    return ()=>{
      current=false;mounted.current=false;generation.current++;operation.current=null;
      const old=selected.current, locator=choice(old);
      selected.current=null;reviewedBundle.current="";
      // 离开原选择只撤下待决交互，不自动撤销已签发记录、不重试。
      if(locator && (old?.state==="pending" || old?.state==="authenticating")) {
        void desktop.cancelNativeBoundedConsent(locator).catch(()=>{});
      }
    };
  },[workspace]);

  useEffect(()=>{
    if(!view?.expires_at || !["pending","authenticating","issued","revoking"].includes(view.state))return;
    const remaining=Date.parse(view.expires_at)-Date.now();
    const timer=setTimeout(()=>setClock(Date.now()),Math.max(0,remaining)+5);
    return ()=>clearTimeout(timer);
  },[view]);

  if(!available)return null;

  const replace=(value:string)=>{
    const old=selected.current, locator=choice(old);
    if(locator && (old?.state==="pending" || old?.state==="authenticating")){
      void desktop.cancelNativeBoundedConsent(locator).catch(()=>{});
    }
    generation.current++;selected.current=null;reviewedBundle.current="";
    setColdLocated(false);setBundle(value);setView(null);setNotice("");setFailed(false);
  };

  const importBundle=async(file:File|undefined)=>{
    if(!file || operation.current || file.size>maxBundleBytes){if(file){setFailed(true);setNotice("冻结包无效或超过 512 KiB。");}return;}
    const token=Symbol(),g=generation.current;
    operation.current=token;setBusy("import");
    try{
      const exact=await file.text();
      if(mounted.current && generation.current===g && operation.current===token){
        if(!bounded(exact)){setFailed(true);setNotice("冻结包无效或超过 512 KiB。");}
        else replace(exact);
      }
    }catch{if(mounted.current && generation.current===g){setFailed(true);setNotice("无法读取明确选择的冻结包。");}}
    finally{if(mounted.current && operation.current===token){operation.current=null;setBusy(null);}}
  };

  const alive=view?.expires_at ? Date.parse(view.expires_at)>clock && Date.parse(view.expires_at)>Date.now():false;
  const state=view && !alive && ["pending","authenticating","issued","revoking"].includes(view.state) ? "expired":view?.state;
  const currentChoice=choice(view);
  const exactCurrent=reviewedBundle.current===bundle;
  const requestKey=currentChoice ? "request:"+currentChoice.challenge_id:"";
  const revokeKey=currentChoice ? "revoke:"+currentChoice.challenge_id:"";
  const prepareKey="prepare:"+bundle;
  const usable=bounded(bundle) && !operation.current && !busy;
  const canPrepare=usable && !coldLocated && exactCurrent && state==="unselected" && !attempted.current.has(prepareKey);
  const canRequest=usable && exactCurrent && state==="pending" && !!currentChoice && alive && !attempted.current.has(requestKey);
  const canCancel=usable && exactCurrent && (state==="pending" || state==="authenticating") && !!currentChoice;
  const canRevoke=usable && exactCurrent && state==="issued" && !!currentChoice && alive && !attempted.current.has(revokeKey);

  const operate=async(kind:Exclude<Operation,"import">)=>{
    if(operation.current || !bounded(bundle))return;
    if(kind==="prepare" && !canPrepare || kind==="request" && !canRequest || kind==="cancel" && !canCancel || kind==="revoke" && !canRevoke)return;
    const token=Symbol(),g=generation.current,exact=bundle,prior=selected.current,locator=choice(prior);
    if(kind==="prepare")attempted.current.add(prepareKey);
    if(kind==="request")attempted.current.add(requestKey);
    if(kind==="revoke")attempted.current.add(revokeKey);
    operation.current=token;setBusy(kind);setNotice("");setFailed(false);
    try{
      const req={workspace,bundle_json:exact};
      const result=kind==="read" ? await desktop.readNativeBoundedConsent(req)
        :kind==="prepare" ? await desktop.prepareNativeBoundedConsent(req)
        :kind==="request" ? await desktop.requestNativeBoundedConsent(locator!)
        :kind==="cancel" ? await desktop.cancelNativeBoundedConsent(locator!)
        :await desktop.revokeNativeBoundedConsent(locator!);
      if(!mounted.current || operation.current!==token || generation.current!==g){
        // 若准备迟回到已离开的页面，只取消原来明确生成且仍待决的挑战。
        if(validBoundedConsentView(result,workspace) && (result.state==="pending" || result.state==="authenticating")){
          const old=choice(result);if(old)void desktop.cancelNativeBoundedConsent(old).catch(()=>{});
        }
        return;
      }
      if(!validBoundedConsentView(result,workspace) ||
         prior && choice(prior) && choice(result) && !sameChoice(prior,result) ||
         kind==="prepare" && !["pending","unconfirmed"].includes(result.state) ||
         kind==="request" && !["issued","cancelled","burned","expired","unconfirmed"].includes(result.state) ||
         kind==="cancel" && !["cancelled","burned","expired","unconfirmed"].includes(result.state) ||
         kind==="revoke" && !["revoked","burned","expired","unconfirmed"].includes(result.state)){
        throw new Error("unconfirmed native receipt");
      }
      selected.current=result;reviewedBundle.current=exact;setView(result);setClock(Date.now());
      if(result.state==="unconfirmed"){setFailed(true);setNotice("本次回执未知，只能显式查询原选择，不重新准备或同意。");}
    }catch{
      if(mounted.current && generation.current===g && operation.current===token){
        // 保留精确 bundle，撤下旧显示。未知不是拒绝、签发或任何已执行结果。
        reviewedBundle.current="";setView(null);setFailed(true);
        setNotice("无法确认本次原生回执。停止，只允许重新查询同一冻结包；不重试授权、撤销或转普通审批。");
      }
    }finally{
      if(mounted.current && operation.current===token){operation.current=null;setBusy(null);}
    }
  };

  const shown=view && state!==view.state ? {...view,state:"expired" as const}:view;
  return <details className="wb-task-disclosure">
    <summary>限定团队本机预授权（两项隔离操作）</summary>
    <section aria-label="独立本机预授权">
      <DecisionBoundedPreparationPanel key={workspace} workspace={workspace} onUse={replace} disabled={!!busy||!!view?.challenge_id||coldLocated}/>
      <p>仅接受新 schema7 原冻结启动包，先查询本进程实际选择。明确准备会创建 App 所有的专属 Host 控制；不会启动工作流、模型或工具。</p><p>包版本为 3：工作区、独立状态目录、原非密钥配置、原交接 JSON 和原启动审阅 JSON。不要提供密码、令牌或已有 Host 标识。</p>
      <label><span>选择明确的非密钥冻结启动包 JSON</span>
        <input type="file" accept=".json,application/json" disabled={!!busy} onChange={ev=>{const f=ev.currentTarget.files?.[0];ev.currentTarget.value="";void importBundle(f);}}/>
      </label>
      <label><span>原冻结启动包 JSON</span><textarea rows={5} value={bundle} spellCheck={false} autoComplete="off" disabled={!!busy}
        onChange={ev=>replace(ev.currentTarget.value)}/></label>
      <button type="button" className="wb-secondary" disabled={!bounded(bundle)||!!busy} onClick={()=>void operate("read")}>只读查询原本机审阅或回执</button>
      {canPrepare && <button type="button" className="wb-secondary" onClick={()=>void operate("prepare")}>明确准备专属 Host 并审阅范围（不运行）</button>}
      {busy && <p role="status">{busy==="request"||busy==="revoke"?"请在本机 macOS 原生清单中作出决定，并验证身份。":"正在核对本次明确选择。"}</p>}
      {notice && <p role={failed?"alert":"status"}>{notice}</p>}
      {shown && <DecisionBoundedConsentSummary value={shown} workspace={workspace}/>}
      {canRequest && <button type="button" className="wb-secondary" onClick={()=>void operate("request")}>打开原生清单并验证本机身份</button>}
      {canCancel && <button type="button" className="wb-secondary" onClick={()=>void operate("cancel")}>取消待决清单</button>}
      {canRevoke && <button type="button" className="wb-secondary" onClick={()=>void operate("revoke")}>通过原生身份验证撤销剩余授权</button>}
      <p>签发不是执行或最终人工验收。原生同意清单本身不启动模型、任务或工具，不自动重试，不退回普通审批。</p>
      {bounded(bundle)&&<DecisionBoundedRunPanel key={workspace+":"+generation.current} workspace={workspace} bundle={bundle} consent={exactCurrent?shown:null} disabled={!!busy} onColdLocate={setColdLocated}/>}
    </section>
  </details>;
}
