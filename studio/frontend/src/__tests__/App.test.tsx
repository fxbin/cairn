import { beforeEach, describe, expect, it, vi } from "vitest";
import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";

const mock = vi.hoisted(() => ({
  health: vi.fn(async () => ({ok:true})),
  listRecentProjects: vi.fn(),
  rememberProject: vi.fn(),
  observeWorkspace: vi.fn(),
  listRuns: vi.fn(),
  inspectRun: vi.fn(),
  pickDirectory: vi.fn(),
  startRun: vi.fn(),
  resumeRun: vi.fn(),
  resolveReconcile: vi.fn(),
  abortRun: vi.fn(),
  cancelRun: vi.fn(),
  submitQueue: vi.fn(),
  listQueue: vi.fn(),
  confirmQueue: vi.fn(),
  cancelQueue: vi.fn(),
  submitSteering: vi.fn(),
  renameSession: vi.fn(async () => ({ ok: true })),
  setSessionFlags: vi.fn(async (_sessionId: string, _pinned: boolean, _archived: boolean) => ({ ok: true })),
  listChanges: vi.fn(),
  diffFile: vi.fn(),
  evidence: vi.fn(),
  saveReviewNote: vi.fn(),
  listReviewNotes: vi.fn(async () => []),
  listProviderPresets: vi.fn(),
  listWorkflows: vi.fn(),
  onStream: vi.fn((_handler?: (event: unknown) => void) => () => {}),
}));
vi.mock("../desktop/client", () => ({ desktop: mock }));
import App from "../App";
import { ReconciliationPanel } from "../workbench/RecoveryPanel";
import { QueuePanel } from "../workbench/QueuePanel";

const sampleRun = (state = "completed", reconcile = false) => ({
  run_id: "r1",
  session_id: "session1",
  task: "修复登陆",
  title: "修复登陆",
  state, phase: state,
  updated_at: "2026-11-02T00:00:00Z",
  created_at: "2026-11-02T00:00:00Z",
  waiting_approval: false,
  waiting_reconcile: reconcile,
  pinned: false, archived: false,
});

function setup() {
  mock.listRecentProjects.mockResolvedValue([{ path: "/tmp/cairn-a", name: "cairn-a", pinned: true, archived: false, last_used: "" }]);
  mock.rememberProject.mockResolvedValue({ ok: true });
  mock.observeWorkspace.mockResolvedValue({ path: "/tmp/cairn-a", exists: true, has_config: true, config_loaded: true, dirty: false });
  mock.listRuns.mockResolvedValue([sampleRun()]);
  mock.inspectRun.mockResolvedValue({ run_id: "r1", state: "completed", summary: {}, events: [] });
  mock.listChanges.mockResolvedValue({ root: "/tmp/cairn-a", entries: [{ relative: "README.md", status: "modified", agent_owned: true }], added: 0, deleted: 0, modified: 1, untracked: 0 });
  mock.diffFile.mockResolvedValue("diff --git a/README.md b/README.md\n@@ -1,1 +1,1 @@\n-old\n+new");
  mock.evidence.mockResolvedValue({ state: "completed", outcome: "ok", trusted: false, verification: { verification_ok: false }, metrics: { input_tokens: 123, output_tokens: 42, usage_estimated: true } });
  mock.listProviderPresets.mockResolvedValue([]);
  mock.listWorkflows.mockResolvedValue([]);
  mock.listQueue.mockResolvedValue([]);
  mock.saveReviewNote.mockResolvedValue({ ok: true });
  mock.onStream.mockReturnValue(() => {});
}

describe("Cairn Studio GUI — real bridge contracts", () => {
  beforeEach(() => { vi.clearAllMocks(); setup(); });

  it("displays composer-first home with real workspace and no fake runs", async () => {
    render(<App />);
    expect(screen.getByTestId("cairn-workbench-shell")).toBeInTheDocument();
    await waitFor(() => expect(mock.listRuns).toHaveBeenCalledWith({ workspace: "/tmp/cairn-a", include_archived: true }));
    expect(screen.getByRole("heading", { name: "今天想让 Cairn 做什么？" })).toBeInTheDocument();
    expect(screen.getByRole("textbox", { name: "描述任务" })).toBeInTheDocument();
  });

  it("preserves linked session ID when continuing a completed Run", async () => {
    mock.startRun.mockResolvedValue({ run_id: "r2", state: "starting" });
    render(<App />);
    await screen.findByRole("button", { name: /修复登陆/ });
    fireEvent.click(screen.getByRole("button", { name: /修复登陆/ }));
    fireEvent.change(screen.getByRole("textbox", { name: "描述任务" }), { target: { value: "写测试" } });
    fireEvent.click(screen.getByRole("button", { name: "提交任务" }));
    await waitFor(() => expect(mock.startRun).toHaveBeenCalledWith(expect.objectContaining({
      workspace: "/tmp/cairn-a", task: "写测试", session_id: "session1", prev_run_id: "r1", require_session_tail: true,
    })));
  });

  it("opens right-hand diff and saves a review note without executing it", async () => {
    render(<App />);
    await screen.findByRole("button", { name: /修复登陆/ });
    fireEvent.click(screen.getByRole("button", { name: /修复登陆/ }));
    fireEvent.click(screen.getByRole("button", { name: "检查变更" }));
    await waitFor(() => expect(mock.diffFile).toHaveBeenCalledWith("/tmp/cairn-a", "README.md"));
    const lineButton = (await screen.findAllByRole("button", { name: "为第 1 行添加意见" }))[0];
    fireEvent.click(lineButton);
    await userEvent.type(screen.getByRole("textbox", { name: "行级审查意见" }), "请核对变更");
    fireEvent.click(screen.getByRole("button", { name: "保存并带回会话" }));
    await waitFor(() => expect(mock.saveReviewNote).toHaveBeenCalledWith(expect.objectContaining({
      workspace: "/tmp/cairn-a", relative: "README.md", line: "1", body: "请核对变更",
    })));
    expect(mock.startRun).not.toHaveBeenCalled();
  });

  it("retains unknown and lost operations in attention while excluding a live command", async () => {
    const pending = sampleRun("running", true);
    mock.listRuns.mockResolvedValue([
      { ...pending, run_id: "unknown", session_id: "unknown", title: "未知命令", operation_liveness: "unknown" },
      { ...pending, run_id: "lost", session_id: "lost", title: "丢失命令", operation_liveness: "owner_lost" },
      { ...pending, waiting_reconcile: false, run_id: "live", session_id: "live", title: "正在执行的命令", operation_liveness: "in_flight", phase_label: "正在执行" },
    ]);
    render(<App />);
    expect(await screen.findByText("执行状况未知")).toBeInTheDocument();
    const attention = screen.getByRole("button", { name: /^需要我/ });
    expect(attention).toHaveTextContent(/需要我\s*2/);
    fireEvent.click(attention);
    expect(screen.getByRole("button", { name: /打开会话 未知命令/ })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /打开会话 丢失命令/ })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /打开会话 正在执行的命令/ })).toBeNull();
  });

  it("does not offer normal retry for a reconcile-required run", async () => {
    mock.listRuns.mockResolvedValue([sampleRun("waiting_reconcile", true)]);
    mock.inspectRun.mockResolvedValue({ run_id: "r1", state: "waiting_reconcile", events: [], summary: {} });
    render(<App />);
    await screen.findByRole("button", { name: /修复登陆/ });
    fireEvent.click(screen.getByRole("button", { name: /修复登陆/ }));
    expect(await screen.findByTestId("reconcile-panel")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "提交人工对账" })).toBeDisabled();
    expect(mock.resumeRun).not.toHaveBeenCalled();
  });
});

describe("Workbench safety-first action panels", () => {
  beforeEach(() => { vi.clearAllMocks(); setup(); });

  it("requires operation, reason and evidence before recording a reconciliation", async () => {
    mock.resolveReconcile.mockResolvedValue({ state: "completed" });
    render(<ReconciliationPanel workspace="/tmp/cairn-a" runId="r1" events={[]} onDone={vi.fn()} onError={vi.fn()} />);
    const submit = screen.getByRole("button", { name: "提交人工对账" });
    expect(submit).toBeDisabled();
    fireEvent.change(screen.getByLabelText("操作 ID"), { target: { value: "op1" } });
    fireEvent.change(screen.getByRole("textbox", { name: "人工核查说明" }), { target: { value: "已检查本地文件" } });
    expect(submit).toBeDisabled();
    fireEvent.change(screen.getByRole("textbox", { name: "证据引用" }), { target: { value: "git:abcd" } });
    fireEvent.click(submit);
    await waitFor(() => expect(mock.resolveReconcile).toHaveBeenCalledWith({
      workspace: "/tmp/cairn-a", run_id: "r1", operation_id: "op1",
      verdict: "abort_run", note: "已检查本地文件", evidence: "git:abcd",
    }));
    expect(mock.resumeRun).not.toHaveBeenCalled();
  });

  it("only starts a pending queued task after explicit confirmation", async () => {
    mock.listQueue.mockResolvedValue([{ input_id: "q1", state: "pending", content_preview: "补测试" }]);
    mock.confirmQueue.mockResolvedValue({ run_id: "r3", state: "running" });
    const onRun = vi.fn();
    render(<QueuePanel workspace="/tmp/cairn-a" revision={0} onRun={onRun} onError={vi.fn()} />);
    await screen.findByText("补测试");
    expect(mock.confirmQueue).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole("button", { name: "确认启动" }));
    await waitFor(() => expect(mock.confirmQueue).toHaveBeenCalledWith({ workspace: "/tmp/cairn-a", input_id: "q1" }));
    await waitFor(() => expect(onRun).toHaveBeenCalledWith("r3"));
  });
});


describe("Workbench interaction parity — single App entry", () => {
  beforeEach(() => {vi.clearAllMocks();setup();});
  const event=(runId:string,seq:number,type:string,payload:Record<string,unknown>={},operation_id?:string)=>({
    schema_version:1,event_id:runId+":"+seq,run_id:runId,workspace_hash:"w",seq,
    occurred_at:"2026-11-02T04:00:00Z",type,payload,operation_id,prev_hash:"",event_hash:"",
  });
  it("Ctrl+Enter queues exactly once and never invokes startRun",async()=>{
    mock.submitQueue.mockResolvedValue({input_id:"q",state:"pending"});
    render(<App/>);
    await screen.findByRole("heading",{name:"今天想让 Cairn 做什么？"});
    await waitFor(()=>expect(mock.listRuns).toHaveBeenCalled());
    const draft=screen.getByRole("textbox",{name:"描述任务"});
    fireEvent.change(draft,{target:{value:"排队执行测试"}});
    fireEvent.keyDown(draft,{key:"Enter",ctrlKey:true});
    await waitFor(()=>expect(mock.submitQueue).toHaveBeenCalledTimes(1));
    expect(mock.startRun).not.toHaveBeenCalled();
  });
  it("queue error restores submitted text and preserves new user input",async()=>{
    let reject!:(e:Error)=>void;
    mock.submitQueue.mockImplementation(()=>new Promise((_,r)=>{reject=r;}));
    render(<App/>);
    await waitFor(()=>expect(mock.listRuns).toHaveBeenCalled());
    const draft=screen.getByRole("textbox",{name:"描述任务"});
    fireEvent.change(draft,{target:{value:"original"}});
    fireEvent.keyDown(draft,{key:"Enter",ctrlKey:true});
    await waitFor(()=>expect(mock.submitQueue).toHaveBeenCalledTimes(1));
    fireEvent.change(draft,{target:{value:"new draft"}});
    await act(async()=>reject(new Error("queue transport failed")));
    expect(draft).toHaveValue("original\nnew draft");
    expect(screen.getByRole("alert")).toHaveTextContent("queue transport failed");
  });
  it("approval transport failure retains fingerprint and lets user retry",async()=>{
    mock.listRuns.mockResolvedValue([{...sampleRun("running"),waiting_approval:true}]);
    mock.inspectRun.mockResolvedValue({run_id:"r1",state:"running",summary:{},events:[
      event("r1",1,"run_created",{task:"修复登陆"}),
      event("r1",2,"approval_requested",{fingerprint:"fp-x",summary:"编辑文件"},"op-1")
    ]});
    mock.resumeRun.mockRejectedValueOnce(new Error("transport failed")).mockResolvedValue({run_id:"r1",state:"resuming"});
    render(<App/>);
    fireEvent.click(await screen.findByRole("button",{name:/打开会话 修复登陆/}));
    const allow=await screen.findByRole("button",{name:"允许并继续"});
    fireEvent.click(allow);
    await waitFor(()=>expect(screen.getByRole("alert")).toHaveTextContent("transport failed"));
    fireEvent.click(allow);
    await waitFor(()=>expect(mock.resumeRun).toHaveBeenCalledTimes(2));
    expect(mock.resumeRun.mock.calls[0][0]).toEqual(expect.objectContaining({run_id:"r1",fingerprint:"fp-x",approve:true}));
    expect(mock.resumeRun.mock.calls[0][0]).not.toHaveProperty("mode");
  });
  it("clears previous run's content before the next inspection resolves",async()=>{
    const run2={...sampleRun(),run_id:"r2",title:"第二个任务",task:"第二个任务"};
    mock.listRuns.mockResolvedValue([sampleRun(),run2]);
    mock.inspectRun.mockImplementation(({run_id}:{run_id:string})=>
      run_id==="r1" ? Promise.resolve({run_id,state:"completed",summary:{},events:[event("r1",1,"run_created",{task:"OLD_RUN_SECRET"})]}) : new Promise(()=>{}));
    render(<App/>);
    fireEvent.click(await screen.findByRole("button",{name:/打开会话 修复登陆/}));
    await screen.findByText("OLD_RUN_SECRET");
    fireEvent.click(screen.getByRole("button",{name:/打开会话 第二个任务/}));
    expect(document.querySelector(".wb-transcript")?.textContent||"").not.toContain("OLD_RUN_SECRET");
  });
  it("opens explicit fork from a run without silently continuing its original session",async()=>{
    mock.startRun.mockResolvedValue({run_id:"fork-r2",state:"starting"});
    render(<App/>);
    await screen.findByRole("button",{name:/打开会话 修复登陆/});
    fireEvent.click(screen.getByRole("button",{name:"管理会话 r1"}));
    fireEvent.click(screen.getByRole("button",{name:"从此 Run 创建分支"}));
    expect(screen.getByText(/从 Run r1 创建新分支/)).toBeInTheDocument();
    fireEvent.change(screen.getByRole("textbox",{name:"描述任务"}),{target:{value:"独立重构分支"}});
    fireEvent.click(screen.getByRole("button",{name:"提交任务"}));
    await waitFor(()=>expect(mock.startRun).toHaveBeenCalledWith(expect.objectContaining({fork_source_run_id:"r1",task:"独立重构分支"})));
    const req=mock.startRun.mock.calls[0][0];
    expect(req.session_id).toBeUndefined();
    expect(req.require_session_tail).toBe(false);
  });
  it("shows real dirty state, bridge health and server-supplied Git counts",async()=>{
    mock.observeWorkspace.mockResolvedValue({path:"/tmp/cairn-a",exists:true,has_config:true,dirty:true,config_loaded:true});
    mock.listChanges.mockResolvedValue({root:"/tmp/cairn-a",entries:[],added:7,modified:3,deleted:2,untracked:4});
    render(<App/>);
    await waitFor(()=>expect(screen.getByText("● 未提交")).toBeInTheDocument());
    expect(screen.getByText(/桥接已连接/)).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button",{name:/打开会话 修复登陆/}));
    fireEvent.click(screen.getByRole("button",{name:"工作台"}));
    expect(await screen.findByTestId("change-summary")).toHaveTextContent("新增 7");
    expect(screen.getByTestId("change-summary")).toHaveTextContent("未跟踪 4");
  });
});


describe("Workbench Journal and workspace isolation",()=>{
 beforeEach(()=>{vi.clearAllMocks();setup();});
 it("polls selected Journal run again so a late approval stop becomes visible",async()=>{
  let reads=0;
  mock.inspectRun.mockImplementation(async()=>{
    reads++;
    const events=reads<2 ? [] : [{
      schema_version:1,event_id:"approval-event",run_id:"r1",workspace_hash:"w",seq:2,
      occurred_at:"2026-11-02T04:01:00Z",type:"approval_requested",payload:{fingerprint:"fp-late",summary:"写入文件"},prev_hash:"",event_hash:"",
    }];
    return {run_id:"r1",state:"waiting_approval",summary:{},events};
  });
  render(<App/>);
  fireEvent.click(await screen.findByRole("button",{name:/打开会话 修复登陆/}));
  await waitFor(()=>expect(mock.inspectRun).toHaveBeenCalled());
  await new Promise(resolve=>setTimeout(resolve,2120));
  expect(mock.inspectRun.mock.calls.length).toBeGreaterThanOrEqual(2);
  expect(await screen.findByRole("button",{name:"允许并继续"})).toBeInTheDocument();
 },8500);
 it("drops stale A→B→A workspace data instead of overwriting the current project",async()=>{
  const a="/tmp/cairn-a",b="/tmp/cairn-b";
  mock.listRecentProjects.mockResolvedValue([
    {path:a,name:"cairn-a",pinned:false,archived:false,last_used:""},
    {path:b,name:"cairn-b",pinned:false,archived:false,last_used:""}
  ]);
  let oldA!: (value:unknown)=>void; let aCalls=0;
  mock.listRuns.mockImplementation(({workspace}:{workspace:string})=>{
    if(workspace===a&&++aCalls===1) return new Promise(resolve=>{oldA=resolve;});
    return Promise.resolve([{...sampleRun(),title:workspace===a?"CURRENT_A":"CURRENT_B",task:workspace===a?"CURRENT_A":"CURRENT_B"}]);
  });
  mock.observeWorkspace.mockImplementation(async(path:string)=>({path,has_config:true,exists:true,dirty:false,config_loaded:true}));
  let handler:((evt:unknown)=>void)|null=null;
  mock.onStream.mockImplementation((cb?: (evt:unknown)=>void)=>{handler=cb || null;return ()=>{};});
  render(<App/>);
  await waitFor(()=>expect(mock.listRuns).toHaveBeenCalledWith({workspace:a, include_archived: true}));
  fireEvent.click(screen.getByRole("button",{name:/cairn-b/}));
  await screen.findByRole("button",{name:/打开会话 CURRENT_B/});
  if(handler)await act(async()=>{handler!({kind:"run.event",workspace:a,run_id:"foreign",event:{run_id:"foreign",seq:1,event_id:"for",type:"assistant_message_appended",payload:{text:"FOREIGN_BODY"}}});});
  expect(document.querySelector(".wb-transcript")?.textContent||"").not.toContain("FOREIGN_BODY");
  fireEvent.click(screen.getByRole("button",{name:/cairn-a/}));
  await screen.findByRole("button",{name:/打开会话 CURRENT_A/});
  await act(async()=>oldA([{...sampleRun(),title:"STALE_A",task:"STALE_A"}]));
  expect(screen.queryByRole("button",{name:/打开会话 STALE_A/})).not.toBeInTheDocument();
 });
});

describe("Workbench read-only run boundary",()=>{
 beforeEach(()=>{vi.clearAllMocks();setup();});
 it("sends an explicit read-only mode with the new run rather than mutating a frozen run",async()=>{
  mock.startRun.mockResolvedValue({run_id:"readonly-r",state:"starting"});
  render(<App/>);
  await waitFor(()=>expect(mock.listRuns).toHaveBeenCalled());
  fireEvent.click(screen.getByRole("checkbox",{name:"只读"}));
  fireEvent.change(screen.getByRole("textbox",{name:"描述任务"}),{target:{value:"只分析，不写文件"}});
  fireEvent.click(screen.getByRole("button",{name:"提交任务"}));
  await waitFor(()=>expect(mock.startRun).toHaveBeenCalledWith(expect.objectContaining({mode:"read-only",task:"只分析，不写文件"})));
 });
});


describe("Workbench narrow window accessibility",()=>{
 beforeEach(()=>{vi.clearAllMocks();setup();});
 it("720px exposes projects and session list via a real drawer and keeps dirty status",async()=>{
   const previous=window.innerWidth;
   Object.defineProperty(window,"innerWidth",{configurable:true,value:720,writable:true});
   try {
     mock.observeWorkspace.mockResolvedValue({path:"/tmp/cairn-a",exists:true,has_config:true,config_loaded:true,dirty:true});
     const {unmount}=render(<App/>);
     await waitFor(()=>expect(mock.listRuns).toHaveBeenCalled());
     expect(screen.getByRole("button",{name:"显示或隐藏侧栏"})).toHaveAttribute("aria-expanded","false");
     expect(screen.queryByRole("button",{name:"关闭导航抽屉"})).not.toBeInTheDocument();
     fireEvent.click(screen.getByRole("button",{name:"显示或隐藏侧栏"}));
     expect(screen.getByRole("button",{name:"关闭导航抽屉"})).toBeInTheDocument();
     expect(screen.getByRole("button",{name:/打开会话 修复登陆/})).toBeInTheDocument();
     expect(screen.getAllByRole("button",{name:/cairn-a/}).length).toBeGreaterThan(0);
     expect(screen.getByText("● 未提交")).toBeInTheDocument();
     fireEvent.keyDown(window,{key:"Escape"});
     expect(screen.queryByRole("button",{name:"关闭导航抽屉"})).not.toBeInTheDocument();
     unmount();
   } finally {
     Object.defineProperty(window,"innerWidth",{configurable:true,value:previous,writable:true});
   }
 });
});

describe("Workbench live refresh after same-project reselection (R1 regression)",()=>{
 const liveRow=(state:string,waitingApproval:boolean)=>({...sampleRun(state),run_id:"r-live",session_id:"session-live",task:"创建 result.txt",title:"创建 result.txt",waiting_approval:waitingApproval});
 const liveEvent=(seq:number,type:string,payload:Record<string,unknown>={})=>({schema_version:1,event_id:`live-e${seq}`,run_id:"r-live",workspace_hash:"w",seq,type,occurred_at:`2026-11-03T00:00:${String(seq).padStart(2,"0")}Z`,payload,prev_hash:"",event_hash:""});
 const approvalEvents=[
   liveEvent(1,"run_created",{task:"创建 result.txt"}),
   liveEvent(2,"run_started"),
   liveEvent(3,"tool_call_proposed",{tool:"write_file",path:"result.txt",summary:"create result.txt"}),
   liveEvent(4,"approval_requested",{fingerprint:"sha256:r1regression",summary:"create result.txt"}),
 ];
 const grantedEvents=[...approvalEvents,liveEvent(5,"approval_granted"),liveEvent(6,"run_resumed"),liveEvent(7,"operation_succeeded"),liveEvent(8,"run_completed",{final_response:"done"})];
 beforeEach(()=>{vi.clearAllMocks();setup();vi.useFakeTimers();});
 // 先在假定时器下卸载组件清理轮询，再恢复真实时钟，避免定时器 ID 跨时钟域误清。
 afterEach(()=>{cleanup();vi.useRealTimers();});
 it("keeps polling alive after reselecting the current project: approval card appears after submit and timeline updates after decision",async()=>{
   mock.startRun.mockResolvedValue({run_id:"r-live",state:"starting"});
   mock.resumeRun.mockResolvedValue({run_id:"r-live",state:"resuming"});
   render(<App/>);
   await act(async()=>{await vi.advanceTimersByTimeAsync(100);});
   // 自动恢复已选中当前项目；再次点击同一项目只递增世代而不改变路径（R1 触发条件）。
   fireEvent.click(document.querySelector(".wb-project-list button") as HTMLElement);
   await act(async()=>{await vi.advanceTimersByTimeAsync(100);});
   mock.listRuns.mockResolvedValue([liveRow("active",false)]);
   fireEvent.change(screen.getByRole("textbox",{name:"描述任务"}),{target:{value:"创建 result.txt"}});
   await act(async()=>{fireEvent.click(screen.getByRole("button",{name:"提交任务"}));await vi.advanceTimersByTimeAsync(50);});
   expect(mock.startRun).toHaveBeenCalledWith(expect.objectContaining({task:"创建 result.txt"}));
   // 轮询必须把含审批请求的 Journal 投影渲染为授权卡，而不是冻结在提交前快照。
   mock.listRuns.mockResolvedValue([liveRow("waiting_approval",true)]);
   mock.inspectRun.mockResolvedValue({run_id:"r-live",state:"waiting_approval",summary:{},events:approvalEvents});
   await act(async()=>{await vi.advanceTimersByTimeAsync(2500);});
   expect(screen.getByText("等待你的授权")).toBeInTheDocument();
   expect(screen.getByText("sha256:r1regression")).toBeInTheDocument();
   fireEvent.click(screen.getByRole("button",{name:"允许并继续"}));
   await act(async()=>{await vi.advanceTimersByTimeAsync(50);});
   expect(mock.resumeRun).toHaveBeenCalledWith(expect.objectContaining({run_id:"r-live",fingerprint:"sha256:r1regression",approve:true}));
   // 决议落库后，轮询必须继续更新时间线：卡片转已授权并出现批准与完成状态。
   mock.listRuns.mockResolvedValue([liveRow("completed",false)]);
   mock.inspectRun.mockResolvedValue({run_id:"r-live",state:"completed",summary:{},events:grantedEvents});
   await act(async()=>{await vi.advanceTimersByTimeAsync(2500);});
   expect(screen.getByText("已授权")).toBeInTheDocument();
   expect(screen.getByText(/已批准操作/)).toBeInTheDocument();
   expect(screen.getByText(/任务完成/)).toBeInTheDocument();
   expect(screen.queryByRole("button",{name:"允许并继续"})).not.toBeInTheDocument();
 });
});

describe("Workbench workspace-switch submit state (issue #33 A)",()=>{
 beforeEach(()=>{vi.useRealTimers();vi.clearAllMocks();setup();});
 it("resets sending when switching workspace mid-submit so the new workspace can submit",async()=>{
  const a="/tmp/cairn-a",b="/tmp/cairn-b";
  mock.listRecentProjects.mockResolvedValue([
   {path:a,name:"cairn-a",pinned:false,archived:false,last_used:""},
   {path:b,name:"cairn-b",pinned:false,archived:false,last_used:""}
  ]);
  let resolveStart!:(value:{run_id:string;state:string})=>void;
  mock.startRun.mockReturnValue(new Promise(resolve=>{resolveStart=resolve;}));
  render(<App/>);
  await waitFor(()=>expect(mock.listRuns).toHaveBeenCalled());
  fireEvent.change(screen.getByRole("textbox",{name:"描述任务"}),{target:{value:"A 的任务"}});
  fireEvent.click(screen.getByRole("button",{name:"提交任务"}));
  await waitFor(()=>expect(mock.startRun).toHaveBeenCalled());
  fireEvent.click(screen.getByRole("button",{name:/cairn-b/}));
  await waitFor(()=>expect(mock.observeWorkspace).toHaveBeenCalledWith(b));
  await act(async()=>{resolveStart({run_id:"rA",state:"starting"});});
  fireEvent.change(screen.getByRole("textbox",{name:"描述任务"}),{target:{value:"B 的任务"}});
  expect(screen.getByRole("button",{name:"提交任务"})).not.toBeDisabled();
  expect(screen.queryByRole("button",{name:"停止"})).not.toBeInTheDocument();
 });
});

describe("Workbench archived selected run state (issue #33 B)",()=>{
 beforeEach(()=>{vi.useRealTimers();vi.clearAllMocks();setup();});
 it("keeps an archived selected run idle via Journal state and lists it in the archive view",async()=>{
  let runs=[{...sampleRun("completed"),run_id:"r1",session_id:"session1",archived:false}];
  mock.listRuns.mockImplementation((req:{workspace:string;include_archived?:boolean})=>
   Promise.resolve((req.include_archived?runs:runs.filter(r=>!r.archived)).map(r=>({...r}))));
  mock.setSessionFlags.mockImplementation(async(sid:string,_pinned:boolean,archived:boolean)=>{
   runs=runs.map(r=>r.session_id===sid?{...r,archived}:r);return{ok:true};
  });
  render(<App/>);
  fireEvent.click(await screen.findByRole("button",{name:/打开会话 修复登陆/}));
  await waitFor(()=>expect(mock.inspectRun).toHaveBeenCalled());
  fireEvent.click(screen.getByRole("button",{name:/管理会话 r1/}));
  fireEvent.click(screen.getByRole("button",{name:"归档会话"}));
  await waitFor(()=>expect(mock.setSessionFlags).toHaveBeenCalledWith("session1",false,true));
  await waitFor(()=>expect(mock.listRuns).toHaveBeenCalledWith(expect.objectContaining({include_archived:true})));
  await waitFor(()=>expect(screen.queryByRole("button",{name:"停止"})).not.toBeInTheDocument());
  expect(screen.getByRole("button",{name:"提交任务"})).toBeInTheDocument();
  fireEvent.click(screen.getByRole("button",{name:"切换已归档会话"}));
  expect(await screen.findByRole("button",{name:/打开会话 修复登陆/})).toBeInTheDocument();
 });
});
