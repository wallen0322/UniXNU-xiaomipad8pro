// SPDX-License-Identifier: BSD-2-Clause-Patent
// Three mechanisms in an opt-in user-class rule. The unprivileged host
// asks for consent. Only the privileged host can ask for a fresh match.
// authd performs its own directory and administrator-group checks.
#include <Security/AuthorizationPlugin.h>
#include <CoreFoundation/CoreFoundation.h>
#include <bsm/libbsm.h>
#include <dispatch/dispatch.h>
#include <libproc.h>
#include <sys/socket.h>
#include <poll.h>
#include <unistd.h>
#include <time.h>
#include <cerrno>
#include <memory>
#include <mutex>
#include <string>
#include "AdminPolicy.h"
#include "../consent_watch.h"

namespace {
using namespace piano_admin;
constexpr char intentKey[] = "com.unixnu.PianoAdmin.intent";
enum class Role { Check, Confirm, Verify };
using Guard = std::lock_guard<std::recursive_mutex>;
uint64_t now() { return clock_gettime_nsec_np(CLOCK_MONOTONIC_RAW) / 1000000; }

struct Mechanism {
    const AuthorizationCallbacks *cb;
    AuthorizationEngineRef engine;
    Role role;
    std::recursive_mutex lock;
    bool invoked = false, stopped = false;
    CFUserNotificationRef notice = nullptr;
    int socket = -1;

    Mechanism(const AuthorizationCallbacks *c, AuthorizationEngineRef e, Role r) : cb(c), engine(e), role(r) {}

    const AuthorizationValue *hint(const char *key, bool immutable = false) const {
        const AuthorizationValue *value = nullptr;
        const auto get = immutable ? cb->GetImmutableHintValue : cb->GetHintValue;
        return get(engine, key, &value) == noErr ? value : nullptr;
    }
    template<class T> bool read(const char *key, T &value, bool immutable = false) const {
        const auto *v = hint(key, immutable);
        if (!v || !v->data || v->length != sizeof(T)) return false;
        std::memcpy(&value, v->data, sizeof(T));
        return true;
    }
    std::string text(const char *key) const {
        const auto *v = hint(key);
        if (!v || !v->data || !v->length || v->length > 128) return {};
        const auto *s = static_cast<const char *>(v->data);
        size_t n = v->length;
        if (s[n-1] == 0) --n;
        return std::memchr(s, 0, n) ? std::string{} : std::string(s, n);
    }

    // Check authd's immutable signing decisions and the live creator's kernel
    // audit token. No display label, application path or UID from the app is trusted.
    bool identify(Request &out) const {
        if (stopped || (role == Role::Confirm) != (geteuid() != 0)) return false;
        uint8_t creator = 0, client = 0;
        if (!read("creator-firstparty-signed", creator, true) || creator != 1 ||
            !read("client-firstparty-signed", client, true) || client != 1 ||
            hint("password-only", true) || hint("tid-prohibited", true) ||
            hint("require-keybag-unlock", true) || hint("no-ui-expected") || hint("required-user") ||
            hint("required-secure-token") || text("require-user-in-group") != "admin") return false;
        audit_token_t token{};
        uint32_t uid = 0, pid = 0, creatorPid = 0;
        if (!read("creator-audit-token", token) || !read("client-pid", pid) ||
            !read("creator-pid", creatorPid) || !read("client-uid", uid) || pid != creatorPid ||
            audit_token_to_pid(token) != static_cast<pid_t>(pid) ||
            audit_token_to_euid(token) != uid || audit_token_to_auid(token) != uid) return false;
        char path[PROC_PIDPATHINFO_MAXSIZE] = {};
        if (proc_pidpath_audittoken(&token, path, sizeof(path)) <= 0) return false;
        out = {uid, static_cast<uint32_t>(audit_token_to_asid(token)), pid,
               static_cast<uint32_t>(audit_token_to_pidversion(token)),
               scope(text("authorize-right").c_str(), text("authorize-rule").c_str(), path)};
        return eligible(out);
    }
    bool storeIntent(const Request &r, Step step) const {
        Intent intent{now(), r, step};
        AuthorizationValue value{sizeof(intent), &intent};
        return cb->SetContextValue(engine, intentKey, kAuthorizationContextFlagVolatile, &value) == noErr;
    }
    bool expected(const Request &r, Step step) const {
        const AuthorizationValue *v = nullptr;
        AuthorizationContextFlags flags{};
        Intent intent{};
        if (cb->GetContextValue(engine, intentKey, &flags, &v) != noErr || !v || !v->data ||
            v->length != sizeof(intent) || flags != kAuthorizationContextFlagVolatile) return false;
        std::memcpy(&intent, v->data, sizeof(intent));
        return current(intent, r, step, now());
    }

    // A single synchronous reply, on a new authenticated socket for each
    // request. Closing or deactivating a mechanism cancels an in-flight scan.
    bool broker(const Request &r, FpAction action) {
        const uint64_t end = now() + (action == FP_ADMIN_CHECK ? 1200 : 12000);
        const int fd = fp_connect();
        if (fd < 0) return false;
        {
            Guard guard(lock);
            if (stopped) { close(fd); return false; }
            socket = fd;
        }
        FpRequest req{};
        req.version = FP_VERSION;
        req.action = action;
        req.uid = r.uid;
        req.value = r.session;
        FpReply reply{};
        bool ok = false;
        if (fp_write_packet(fd, &req, sizeof(req), 250)) {
            const auto start = now();
            if (start < end && fp_read_packet(fd, &reply, sizeof(reply), static_cast<unsigned>(end - start)) &&
                accepted(r, action, reply)) {
                pollfd p{fd, POLLIN, 0};
                char extra;
                ok = poll(&p, 1, 150) > 0 && !(p.revents & (POLLERR | POLLNVAL)) &&
                     recv(fd, &extra, 1, MSG_DONTWAIT) == 0 && now() < end;
            }
        }
        Guard guard(lock);
        socket = -1;
        close(fd);
        return ok && !stopped;
    }

    AuthorizationResult confirm(const Request &r) {
        int monitor = fp_watch_consent();
        if (monitor < 0) return kAuthorizationResultDeny;
        CFArrayRef languages = CFLocaleCopyPreferredLanguages();
        const bool zh = languages && CFArrayGetCount(languages) &&
            CFStringHasPrefix(static_cast<CFStringRef>(CFArrayGetValueAtIndex(languages, 0)), CFSTR("zh"));
        if (languages) CFRelease(languages);
        const bool install = r.right == Right::Install;
        const void *keys[] = {kCFUserNotificationAlertHeaderKey, kCFUserNotificationAlertMessageKey,
                             kCFUserNotificationDefaultButtonTitleKey, kCFUserNotificationAlternateButtonTitleKey,
                             kCFUserNotificationOtherButtonTitleKey};
        const void *values[] = {
            install ? (zh ? CFSTR("安装器请求安装软件") : CFSTR("Installer wants to install software")) :
                      (zh ? CFSTR("系统设置请求修改设置") : CFSTR("System Settings wants to make changes")),
            zh ? CFSTR("仅在你发起此操作时批准。选择“使用指纹”后，请在 8 秒内轻触侧边指纹键。") :
                 CFSTR("Only approve a request you started. Choose Use Fingerprint and touch the side sensor within 8 seconds."),
            zh ? CFSTR("使用密码") : CFSTR("Use Password"),
            zh ? CFSTR("使用指纹") : CFSTR("Use Fingerprint"),
            zh ? CFSTR("取消") : CFSTR("Cancel")};
        CFDictionaryRef options = CFDictionaryCreate(nullptr, keys, values, 5,
            &kCFTypeDictionaryKeyCallBacks, &kCFTypeDictionaryValueCallBacks);
        if (!options) {
            notify_cancel(monitor);
            return kAuthorizationResultDeny;
        }
        SInt32 error = 0;
        {
            Guard guard(lock);
            if (!stopped) notice = CFUserNotificationCreate(nullptr, 20, kCFUserNotificationCautionAlertLevel, &error, options);
        }
        CFRelease(options);
        if (!notice) {
            notify_cancel(monitor);
            return kAuthorizationResultDeny;
        }
        CFOptionFlags reply = kCFUserNotificationCancelResponse;
        if (!error) error = CFUserNotificationReceiveResponse(notice, 21, &reply);
        Guard guard(lock);
        CFRelease(notice);
        notice = nullptr;
        if (!fp_finish_consent(monitor) || stopped) return kAuthorizationResultUserCanceled;
        if (error) return kAuthorizationResultDeny;
        if (reply == kCFUserNotificationCancelResponse || reply == kCFUserNotificationOtherResponse)
            return kAuthorizationResultUserCanceled;
        if (reply != kCFUserNotificationAlternateResponse || !expected(r, Step::Checked)) return kAuthorizationResultDeny;
        return storeIntent(r, Step::Consented) ? kAuthorizationResultAllow : kAuthorizationResultDeny;
    }

    AuthorizationResult run() {
        Request r{};
        {
            Guard guard(lock);
            if (!identify(r) || (role == Role::Confirm && !expected(r, Step::Checked)) ||
                (role == Role::Verify && !expected(r, Step::Consented))) return kAuthorizationResultDeny;
        }
        if (role == Role::Confirm) return confirm(r);
        if (!broker(r, role == Role::Check ? FP_ADMIN_CHECK : FP_ADMIN_VERIFY)) return kAuthorizationResultDeny;
        Guard guard(lock);
        Request live{};
        if (!identify(live) || live.uid != r.uid || live.pid != r.pid || live.pidVersion != r.pidVersion ||
            live.right != r.right || live.session != r.session) return kAuthorizationResultDeny;
        if (role == Role::Check) return storeIntent(r, Step::Checked) ? kAuthorizationResultAllow : kAuthorizationResultDeny;
        if (!expected(live, Step::Consented)) return kAuthorizationResultDeny;
        // Only the verified account ID goes back to authd for its user rule.
        // The plug-in never requests, imports or synthesizes a Mac password.
        AuthorizationValue account{sizeof(live.uid), &live.uid};
        return cb->SetContextValue(engine, "uid", kAuthorizationContextFlagVolatile, &account) == noErr
            ? kAuthorizationResultAllow : kAuthorizationResultDeny;
    }
    void stop() {
        Guard guard(lock);
        stopped = true;
        if (socket >= 0) shutdown(socket, SHUT_RDWR);
        if (notice) CFUserNotificationCancel(notice);
    }
};

struct Plugin { const AuthorizationCallbacks *cb; };
using Handle = std::shared_ptr<Mechanism>;
OSStatus create(AuthorizationPluginRef plugin, AuthorizationEngineRef engine, AuthorizationMechanismId name,
                AuthorizationMechanismRef *out) {
    Role role;
    if (!strcmp(name, "check")) role = Role::Check;
    else if (!strcmp(name, "confirm")) role = Role::Confirm;
    else if (!strcmp(name, "verify")) role = Role::Verify;
    else return errAuthorizationInvalidRef;
    *out = new Handle(std::make_shared<Mechanism>(static_cast<Plugin *>(plugin)->cb, engine, role));
    return noErr;
}
OSStatus invoke(AuthorizationMechanismRef ref) {
    Handle m = *static_cast<Handle *>(ref);
    Guard guard(m->lock);
    if (m->stopped || m->invoked) return errAuthorizationInvalidRef;
    m->invoked = true;
    dispatch_async(dispatch_get_global_queue(QOS_CLASS_USER_INITIATED, 0), ^{
        AuthorizationResult result = m->run();
        Guard done(m->lock);
        if (!m->stopped) m->cb->SetResult(m->engine, result);
    });
    return noErr;
}
OSStatus deactivate(AuthorizationMechanismRef ref) {
    Handle m = *static_cast<Handle *>(ref);
    m->stop();
    return m->cb->DidDeactivate(m->engine);
}
OSStatus destroy(AuthorizationMechanismRef ref) {
    auto *m = static_cast<Handle *>(ref);
    (*m)->stop();
    delete m;
    return noErr;
}
OSStatus unload(AuthorizationPluginRef plugin) {
    delete static_cast<Plugin *>(plugin);
    return noErr;
}
const AuthorizationPluginInterface api{kAuthorizationPluginInterfaceVersion, unload, create, invoke, deactivate, destroy};
} // namespace

extern "C" OSStatus AuthorizationPluginCreate(const AuthorizationCallbacks *cb, AuthorizationPluginRef *out,
                                               const AuthorizationPluginInterface **interfaceOut) {
    if (!cb->GetImmutableHintValue || !cb->GetHintValue || !cb->GetContextValue || !cb->SetContextValue ||
        !cb->SetResult || !cb->DidDeactivate) return errAuthorizationInvalidRef;
    *out = new Plugin{cb};
    *interfaceOut = &api;
    return noErr;
}
