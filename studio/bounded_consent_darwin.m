//go:build darwin && cgo && !server

// [INPUT]: 原生窗口、App 派生的精确清单和一次进程内交互编号。
// [OUTPUT]: 通过 Cocoa 原生 sheet 明确选择，再取得真实系统本机认证结果。
// [POS]: 不接 WebView 指令、不读取凭据、不构造或持久化任何业务授权。
// [PROTOCOL]: Update this header on change, then check AGENTS.md
//
// Author: fxbin
#import <Cocoa/Cocoa.h>
#import <LocalAuthentication/LocalAuthentication.h>
#import <SystemConfiguration/SystemConfiguration.h>
#import <dispatch/dispatch.h>
#include <stdint.h>
#include <stddef.h>
#include <unistd.h>

extern void cairnBoundedConsentFinished(uint64_t token, int outcome, uint32_t uid);

enum {
	CairnNativeAccepted = 1,
	CairnNativeDeclined = 2,
	CairnNativeUnavailable = 3,
	CairnNativeCancelled = 4,
	CairnNativeAuthFailed = 5
};

@interface CairnBoundedNativeSession : NSObject
@property(nonatomic) uint64_t token;
@property(nonatomic) uid_t uid;
@property(nonatomic) BOOL done;
@property(nonatomic, weak) NSWindow *window;
@property(nonatomic, strong) NSAlert *alert;
@property(nonatomic, strong) LAContext *authContext;
@property(nonatomic, strong) id closeObserver;
@property(nonatomic, copy) NSString *reason;
@end

@implementation CairnBoundedNativeSession
@end

// 所有会话状态只在 AppKit 主线程访问。
static CairnBoundedNativeSession *cairnActiveNativeConsent = nil;

static BOOL cairnNativeLocalUser(uid_t *out) {
	uid_t uid = 0;
	gid_t gid = 0;
	CFStringRef name = SCDynamicStoreCopyConsoleUser(NULL, &uid, &gid);
	if (name == NULL) {
		return NO;
	}
	CFRelease(name);
	if (uid == 0 || uid != getuid() || uid != geteuid()) {
		return NO;
	}
	*out = uid;
	return YES;
}

static void cairnNativeFinish(CairnBoundedNativeSession *session, int outcome, BOOL closeSheet) {
	if (session == nil || cairnActiveNativeConsent != session || session.done) {
		return;
	}
	session.done = YES;
	if (session.closeObserver != nil) {
		[[NSNotificationCenter defaultCenter] removeObserver:session.closeObserver];
		session.closeObserver = nil;
	}
	[session.authContext invalidate];
	session.authContext = nil;
	NSWindow *parent = session.window;
	NSWindow *sheet = session.alert.window;
	if (closeSheet && parent != nil && sheet != nil && parent.attachedSheet == sheet) {
		[parent endSheet:sheet returnCode:NSModalResponseAbort];
	}
	cairnActiveNativeConsent = nil;
	cairnBoundedConsentFinished(session.token, outcome, (uint32_t)session.uid);
}

static void cairnNativeAuthenticate(CairnBoundedNativeSession *session) {
	uid_t uid = 0;
	NSWindow *parent = session.window;
	if (cairnActiveNativeConsent != session || session.done || !cairnNativeLocalUser(&uid) || uid != session.uid ||
		parent == nil || ![parent isVisible] || ![NSApp isActive]) {
		cairnNativeFinish(session, CairnNativeUnavailable, NO);
		return;
	}
	// 始终使用独立认证上下文，不复用此前认证或解锁宽限。
	LAContext *local = [[LAContext alloc] init];
	local.touchIDAuthenticationAllowableReuseDuration = 0;
	local.localizedCancelTitle = @"取消授权";
	session.authContext = local;
	NSError *policyError = nil;
	if (![local canEvaluatePolicy:LAPolicyDeviceOwnerAuthentication error:&policyError]) {
		cairnNativeFinish(session, CairnNativeUnavailable, NO);
		return;
	}
	[local evaluatePolicy:LAPolicyDeviceOwnerAuthentication localizedReason:session.reason reply:^(BOOL success, NSError *error) {
		// 系统回调位于私有队列；原始系统错误不离开原生桥。
		dispatch_async(dispatch_get_main_queue(), ^{
			uid_t actualUID = 0;
			NSWindow *originalWindow = session.window;
			if (cairnActiveNativeConsent != session || session.done) {
				return;
			}
			if (!success || error != nil) {
				cairnNativeFinish(session, CairnNativeAuthFailed, NO);
				return;
			}
			if (!cairnNativeLocalUser(&actualUID) || actualUID != session.uid || originalWindow == nil || ![originalWindow isVisible]) {
				cairnNativeFinish(session, CairnNativeUnavailable, NO);
				return;
			}
			cairnNativeFinish(session, CairnNativeAccepted, NO);
		});
	}];
}

int cairnBoundedNativeBegin(void *window, const char *detail, size_t detailLength, const char *reason, size_t reasonLength, uint64_t token, int revoke) {
	uid_t uid = 0;
	if (![NSThread isMainThread] || cairnActiveNativeConsent != nil || window == NULL || token == 0 || (revoke != 0 && revoke != 1) ||
		detail == NULL || detailLength == 0 || detailLength > 16384 || reason == NULL || reasonLength == 0 || reasonLength > 512 ||
		!cairnNativeLocalUser(&uid) || ![NSApp isActive]) {
		return 0;
	}
	NSWindow *parent = (__bridge NSWindow *)window;
	if (parent == nil || ![parent isVisible] || ![parent isKeyWindow] || parent.attachedSheet != nil) {
		return 0;
	}
	NSString *body = [[NSString alloc] initWithBytes:detail length:detailLength encoding:NSUTF8StringEncoding];
	NSString *why = [[NSString alloc] initWithBytes:reason length:reasonLength encoding:NSUTF8StringEncoding];
	if (body == nil || why == nil) {
		return 0;
	}
	CairnBoundedNativeSession *session = [[CairnBoundedNativeSession alloc] init];
	session.token = token;
	session.uid = uid;
	session.window = parent;
	session.reason = why;
	NSAlert *alert = [[NSAlert alloc] init];
	session.alert = alert;
	[alert setAlertStyle:NSAlertStyleWarning];
	[alert setMessageText:revoke ? @"撤销限定团队授权" : @"确认限定团队操作"];
	[alert setInformativeText:revoke ? @"撤销剩余操作后，不会自动恢复普通审批或重试；已经发生的效果不会撤回。请验证本机身份。" : @"请核对完整的两项操作与范围。确认后由 macOS 验证本机用户身份；这不批准最终任务验收。"];
	NSButton *permit = [alert addButtonWithTitle:revoke ? @"确认撤销并验证身份" : @"确认清单并验证身份"];
	NSButton *cancel = [alert addButtonWithTitle:@"取消本次交互"];
	// 明确拒绝默认回车的正向操作；回车或 Escape 均退出当前授权交互。
	[permit setKeyEquivalent:@""];
	[cancel setKeyEquivalent:@"\e"];

	NSScrollView *scroll = [[NSScrollView alloc] initWithFrame:NSMakeRect(0, 0, 500, 280)];
	[scroll setHasVerticalScroller:YES];
	[scroll setBorderType:NSBezelBorder];
	NSTextView *text = [[NSTextView alloc] initWithFrame:scroll.contentView.bounds];
	[text setEditable:NO];
	[text setSelectable:YES];
	[text setRichText:NO];
	[text setVerticallyResizable:YES];
	[text setHorizontallyResizable:NO];
	[text setAutoresizingMask:NSViewWidthSizable];
	[text.textContainer setWidthTracksTextView:YES];
	[text setFont:[NSFont systemFontOfSize:12]];
	[text setString:body];
	[scroll setDocumentView:text];
	[alert setAccessoryView:scroll];
	[alert.window setDefaultButtonCell:(NSButtonCell *)[cancel cell]];
	cairnActiveNativeConsent = session;
	session.closeObserver = [[NSNotificationCenter defaultCenter] addObserverForName:NSWindowWillCloseNotification object:parent queue:[NSOperationQueue mainQueue] usingBlock:^(NSNotification *note) {
		(void)note;
		cairnNativeFinish(session, CairnNativeCancelled, YES);
	}];
	[alert beginSheetModalForWindow:parent completionHandler:^(NSModalResponse response) {
		if (cairnActiveNativeConsent != session || session.done) {
			return;
		}
		if (response != NSAlertFirstButtonReturn) {
			cairnNativeFinish(session, CairnNativeDeclined, NO);
			return;
		}
		cairnNativeAuthenticate(session);
	}];
	// sheet 建立后再次明确默认拒绝，避免 AppKit 默认首按钮。
	[alert.window setDefaultButtonCell:(NSButtonCell *)[cancel cell]];
	return 1;
}

void cairnBoundedNativeCancel(uint64_t token) {
	if (![NSThread isMainThread] || cairnActiveNativeConsent == nil || cairnActiveNativeConsent.token != token) {
		return;
	}
	cairnNativeFinish(cairnActiveNativeConsent, CairnNativeCancelled, YES);
}
