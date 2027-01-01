// SPDX-License-Identifier: BSD-2-Clause-Patent
// Copyright (c) 2026, UniXNU contributors. All rights reserved.
//
// piano-unlockd's face unlock. The decision is made here and nowhere else: this starts the camera helper, compares its numbers with the
// templates only root can read, and gives the password to the login window's plug-in, which waits on a connection of its own.
//
//   {"cmd":"face_wait"}                      SecurityAgentHelper only. One JSON line per event until either side closes:
//        {"event":"off"}                     no face unlock now (none enrolled, paused, or no password in memory); the service closes
//        {"event":"ready"} / "looking"       the camera is off / on
//        {"event":"match","ok":true,"username":..,"password":..}
//      "look\n" asks for another look. A plug-in that also sets "fingerprint":true may ask "finger\n" for a fresh
//      lock-screen scan. finger_ready/both_ready, finger_reading, finger_retry/both_retry and finger_match are its events.
//      No incoming command supplies an identity, a finger ID, a match or a password for these checks.
//   {"cmd":"face_enroll","password":..}      Piano Monitor, the console's user, and that user's Mac password:
//        {"event":"preview","bytes":N,"width":..,"height":..,"look":..,"x":..,"y":..,"w":..,"h":..} and N bytes of RGB
//        {"event":"kept","count":N} / "another" / "done" / "error" with "error":..
//   {"cmd":"face_delete"}
//
// The Mac password is never written for this. It is kept in locked memory from the last PIN, pattern or password on, and wiped when face
// unlock pauses, when the face is deleted, when it stops being the account's password and when the service ends. It belongs to one account
// and one state of the vault: another user's login, another owner, and a PIN or pattern that is changed or deleted wipe it as well.
//
// A match belongs to one session: one login window, one stretch of an awake system with the display on, one password. Whatever ends any of
// these raises session_, and nothing that began under an earlier number releases anything.
#pragma once

#include <errno.h>
#include <fcntl.h>
#include <os/log.h>
#include <poll.h>
#include <signal.h>
#include <spawn.h>
#include <sys/mman.h>
#include <sys/socket.h>
#include <sys/wait.h>
#include <time.h>
#include <unistd.h>
#include <condition_variable>
#include <functional>
#include <mutex>
#include <string>
#include <system_error>
#include <thread>

#include "FaceCore.h"
#include "../PianoFingerprint.h"

namespace piano_face {

inline uint64_t nowMs() { return clock_gettime_nsec_np(CLOCK_MONOTONIC_RAW) / 1000000u; }   // goes on while the system sleeps

// The password, in one page that is not swapped out.
class LockedSecret {
public:
    LockedSecret() {
        void *p = mmap(nullptr, kSize, PROT_READ | PROT_WRITE, MAP_ANON | MAP_PRIVATE, -1, 0);
        if (p == MAP_FAILED) return;
        if (mlock(p, kSize) == 0) page_ = static_cast<char *>(p);
        else munmap(p, kSize);
    }
    ~LockedSecret() {
        wipe();
        if (page_) munmap(page_, kSize);
    }
    LockedSecret(const LockedSecret &) = delete;
    LockedSecret &operator=(const LockedSecret &) = delete;

    bool set(const std::string &s) {
        wipe();
        if (!page_ || s.empty() || s.size() > kSize) return false;
        memcpy(page_, s.data(), s.size());
        size_ = s.size();
        return true;
    }
    bool is(const std::string &s) const { return page_ && size_ == s.size() && memcmp(page_, s.data(), size_) == 0; }
    std::string copy() const { return std::string(page_ ? page_ : "", size_); }
    void wipe() {
        if (page_) piano_unlock::secureZero(page_, kSize);
        size_ = 0;
    }
    bool empty() const { return !size_; }

private:
    static constexpr size_t kSize = 16384;
    char *page_ = nullptr;
    size_t size_ = 0;
};

enum class PasswordIs { Right, Wrong, Unknown };
using piano_fingerprint::FingerScan;

// Whose vault it is, and what its PIN and pattern slots are now. The seal only says "another one".
struct VaultState {
    std::string user, seal;
    bool operator==(const VaultState &o) const { return user == o.user && seal == o.seal; }
};

// What the service supplies. None of these may call back into FaceService.
struct Hooks {
    std::string helper;                                                   // piano-facecam's path
    std::function<bool(std::string &json)> load;
    std::function<bool(const std::string &json)> save;                    // root only, 0600
    std::function<void()> remove;
    std::function<PasswordIs(const std::string &user, const std::string &password)> verify;
    std::function<bool()> lockedOut;                                      // the PIN's lock-out is on
    std::function<bool(VaultState &now)> vault;                           // false without a PIN or pattern
    std::function<std::string()> consoleUser;                             // who sits at the console now; "" for the login window
    std::function<void()> changed;                                        // the status is another one
    // Optional piano-fpd integration. Only the privileged service makes these calls.
    std::function<uint32_t(const std::string &)> fingerprintOwner;         // opt-in and enrolled; 0 on any error
    std::function<bool(uint32_t)> fingerprintLocked;                     // console UID and locked keybag
    std::function<FingerScan(uint32_t, const std::function<bool()> &)> fingerprintVerify;
};

struct Caller {
    piano_unlock::PeerRights may;
    bool consoleUser = false;
    std::string username;   // of the peer's uid
};

class FaceService {
public:
    explicit FaceService(Hooks hooks) : hooks_(std::move(hooks)) {
        std::string json;
        if (hooks_.load(json) && parseTemplates(json, templates_)) policy_.enrolled = centre(templates_.faces, centre_);
        piano_unlock::secureZeroString(json);
    }
    ~FaceService() { stop(); }

    // The commands above. True: this was one of them, and FD is finished with.
    bool serve(int fd, const std::string &request, const Caller &caller) {
        using namespace piano_unlock::json_detail;
        std::string cmd;
        if (!findJsonString(request, "cmd", cmd)) return false;
        if (cmd == "face_wait") {
            bool finger = false, automatic = false;
            (void)findJsonBool(request, "fingerprint", finger);
            (void)findJsonBool(request, "fingerprintWake", automatic);
            if (mayAsk(Ask::Wait, caller.may, caller.consoleUser, false)) wait(fd, finger, automatic);
            else refuse(fd, "unauthorized");
        } else if (cmd == "face_enroll") {
            std::string password;
            (void)findJsonString(request, "password", password);
            enroll(fd, caller, password);
            piano_unlock::secureZeroString(password);
        } else if (cmd == "face_delete") {
            if (!mayAsk(Ask::Delete, caller.may, caller.consoleUser, false)) return refuse(fd, "unauthorized"), true;
            forget();
            (void)event(fd, "done");
        } else {
            return false;
        }
        return true;
    }

    // A PIN, a pattern or the Mac password was right, whoever asked. It never waits for the camera helper.
    void secretAccepted(const std::string &user, const std::string &password, bool fromLoginWindow = false) {
        // A manual login wins over a pending scan. Stop it before checking
        // enrollment so the broker can return its sensor to the next session.
        {
            std::lock_guard<std::mutex> lock(mutex_);
            scanPolicy_.pendingWake = false;
            if (scanning_) ++session_;
        }
        // Never retain a second copy. Without a face or an explicit, enrolled lock-screen opt-in there is no cache.
        const uint32_t uid = fromLoginWindow && hooks_.fingerprintOwner && hooks_.fingerprintLocked && hooks_.fingerprintVerify
                           ? hooks_.fingerprintOwner(user) : 0;
        std::lock_guard<std::mutex> lock(mutex_);
        VaultState now;
        if ((!policy_.enrolled && !uid) || (policy_.enrolled && user != templates_.username) ||
            !hooks_.vault(now) || now.user != user || !password_.set(password)) return endSecret();
        ++session_;
        fingerUid_ = uid;
        scanPolicy_ = {};
        vault_ = std::move(now);
        policy_.secretAccepted();
    }

    // A different user ends both checks. The login window ("") can keep the original face-only session,
    // but a fingerprint needs an identified console owner and must be armed again by a manual login.
    void consoleIs(const std::string &user) {
        std::lock_guard<std::mutex> lock(mutex_);
        if (!recording_.empty() && user != recording_) {
            userLeft_ = true;
            interrupt();
        }
        if (!policy_.armed || user == vault_.user) return;
        if (!user.empty()) return endSecret();
        if (fingerUid_) {
            const bool offered = fingerWindow_;
            dropFinger();
            if (offered && policy_.enrolled) ready();
        }
    }

    // The vault was written. (Whatever else changes it is noticed at the next use.)
    void vaultChanged() {
        std::lock_guard<std::mutex> lock(mutex_);
        (void)armed();
    }

    // The Mac password is another one than the vault's.
    void passwordChanged() {
        std::lock_guard<std::mutex> lock(mutex_);
        endSecret();
    }

    // The panel went on or off. Off ends the camera at once.
    void displayWent(bool on) {
        std::unique_lock<std::mutex> lock(mutex_);
        if (on == policy_.displayOn) return;
        ++session_;
        policy_.displayWent(on, nowMs());
        // Only a real panel wake of an already locked, identified session.
        // No automatic scan on a fresh manual lock or an unlocked wake.
        scanPolicy_.pendingWake = on && fingerUid_ && policy_.armed && hooks_.fingerprintLocked(fingerUid_) &&
                                  hooks_.consoleUser() == vault_.user && !hooks_.lockedOut();
        if (!on) cancel(lock);
        else if (waiter_ >= 0) maybeLook(false);
    }

    void willSleep() {
        std::unique_lock<std::mutex> lock(mutex_);
        scanPolicy_.pendingWake = false;
        ++session_;
        cancel(lock);
    }

    void stop() {
        std::unique_lock<std::mutex> lock(mutex_);
        endSecret();
        cancel(lock);
        idle_.wait_for(lock, std::chrono::seconds(3), [&] { return !busy_; });
    }

    std::string statusJson() {
        std::lock_guard<std::mutex> lock(mutex_);
        (void)armed();
        auto b = [](bool v) { return v ? "true" : "false"; };
        return std::string(",\"faceEnrolled\":") + b(policy_.enrolled) + ",\"faceReady\":" + b(policy_.ready()) + ",\"facePaused\":" + b(policy_.paused());
    }

private:
    static bool send(int fd, const void *data, size_t size) {
        for (const char *p = static_cast<const char *>(data); size;) {
            const ssize_t n = write(fd, p, size);
            if (n < 0 && errno == EINTR) continue;
            if (n <= 0) return false;
            p += n, size -= size_t(n);
        }
        return true;
    }
    static bool event(int fd, const char *name, const std::string &more = "") {
        const std::string line = "{\"ok\":true,\"event\":\"" + std::string(name) + "\"" + more + "}\n";
        return send(fd, line.data(), line.size());
    }
    static void refuse(int fd, const char *error) {
        const std::string line = "{\"ok\":false,\"event\":\"error\",\"error\":\"" + std::string(error) + "\"}\n";
        (void)send(fd, line.data(), line.size());
    }

    // ---- whose password it is (mutex_ held) --------------------------------------------------------------------------------------------
    // Nothing waits here. A check that runs is for nobody now.
    void endSecret() {
        ++session_;
        const bool had = policy_.armed;
        policy_.armed = false, policy_.matchedAt = 0;
        scanPolicy_.pendingWake = false;
        fingerUid_ = 0;
        fingerWindow_ = false;
        password_.wipe();
        vault_ = {};
        if (checking_) interrupt();
        if (had && waiter_ >= 0) (void)event(waiter_, "off");
    }

    // Is there a password, and is the vault still the one it came with?
    bool armed() {
        if (!policy_.armed) return false;
        VaultState now;
        if (hooks_.vault(now) && now == vault_) return true;
        endSecret();
        return false;
    }

    // ---- the camera helper: one at a time ------------------------------------------------------------------------------------------
    // Before allowing the panel or the system to go down: the helper is gone, or a second has passed.
    void cancel(std::unique_lock<std::mutex> &lock) {
        if (!busy_) return;
        interrupt();
        idle_.wait_for(lock, std::chrono::seconds(1), [&] { return !helperLives_; });
    }

    void interrupt() {   // mutex_ held; no waiting
        if (busy_) cancelled_ = true;
        if (helper_ > 0) (void)kill(helper_, SIGKILL);
    }

    static bool receive(int fd, void *data, size_t size, uint64_t deadline) {
        for (char *p = static_cast<char *>(data); size;) {
            const uint64_t now = nowMs();
            if (now >= deadline) return false;
            struct pollfd pf = {fd, POLLIN, 0};
            const int ready = poll(&pf, 1, int(deadline - now));
            if (ready < 0 && errno == EINTR) continue;
            if (ready <= 0) return false;
            const ssize_t n = read(fd, p, size);
            if (n < 0 && errno == EINTR) continue;
            if (n <= 0) return false;
            p += n, size -= size_t(n);
        }
        return true;
    }

    // busy_ is set by the caller. EACH gets every packet with the time since the camera's start and returns false when it has seen enough.
    // The helper is dead when this returns, whatever happened. The answer: did the camera run?
    template <class Each> bool runHelper(const char *mode, uint32_t limitMs, Each &&each) {
        int pair[2];
        if (socketpair(AF_UNIX, SOCK_STREAM, 0, pair) != 0) return false;
        (void)fcntl(pair[0], F_SETFD, FD_CLOEXEC);
        (void)fcntl(pair[1], F_SETFD, FD_CLOEXEC);
        posix_spawn_file_actions_t files;
        posix_spawnattr_t attr;
        posix_spawn_file_actions_init(&files);
        posix_spawnattr_init(&attr);
        posix_spawn_file_actions_adddup2(&files, pair[1], 0);
        posix_spawn_file_actions_addopen(&files, 1, "/dev/null", O_WRONLY, 0);
        posix_spawn_file_actions_addopen(&files, 2, "/dev/null", O_WRONLY, 0);
        sigset_t none, all;
        sigemptyset(&none), sigfillset(&all);
        posix_spawnattr_setsigmask(&attr, &none);
        posix_spawnattr_setsigdefault(&attr, &all);
        posix_spawnattr_setflags(&attr, POSIX_SPAWN_CLOEXEC_DEFAULT | POSIX_SPAWN_SETSIGMASK | POSIX_SPAWN_SETSIGDEF);
        std::string quarters;
        bool wanted;
        {
            std::lock_guard<std::mutex> lock(mutex_);
            quarters = std::to_string(quarters_ & 3);
            wanted = helperLives_ = !cancelled_;
        }
        // Neither the start nor the end of a process may hold the lock: a PIN would wait for it.
        pid_t pid = -1;
        char *argv[] = {const_cast<char *>(hooks_.helper.c_str()), const_cast<char *>(mode), quarters.data(), nullptr};
        char *env[] = {nullptr};
        if (!wanted || posix_spawn(&pid, hooks_.helper.c_str(), &files, &attr, argv, env) != 0) pid = -1;
        {
            std::lock_guard<std::mutex> lock(mutex_);
            helper_ = pid;
            if (pid > 0 && cancelled_) (void)kill(pid, SIGKILL);
        }
        posix_spawn_file_actions_destroy(&files);
        posix_spawnattr_destroy(&attr);
        close(pair[1]);

        bool camera = false;
        if (pid > 0) {
            uint64_t started = 0, deadline = nowMs() + kStartMs;
            std::vector<uint8_t> body;
            for (PacketHead head; receive(pair[0], &head, sizeof(head), deadline) && packetFits(head);) {
                body.resize(head.bytes);
                if (!receive(pair[0], body.data(), body.size(), deadline)) break;
                if (head.kind == kPacketError) {
                    uint32_t code;
                    memcpy(&code, body.data(), sizeof(code));
                    os_log(OS_LOG_DEFAULT, "[piano-unlockd] face: the camera helper stopped (%u)", code);
                    break;
                }
                if (head.kind == kPacketStarted) {
                    if (!started) started = nowMs(), deadline = started + limitMs, camera = true;
                    continue;
                }
                if (!started || !each(head.kind, body, nowMs() - started)) break;
            }
            piano_unlock::secureZero(body.data(), body.size());
            {
                std::lock_guard<std::mutex> lock(mutex_);
                (void)kill(pid, SIGKILL);
                helper_ = -1;   // not reaped yet, so nobody signals a pid that is somebody else's by then
            }
            // A process that hangs in the camera's driver does not die before the driver lets go. Only this thread waits for that.
            while (waitpid(pid, nullptr, 0) < 0 && errno == EINTR) {}
        }
        {
            std::lock_guard<std::mutex> lock(mutex_);
            helperLives_ = false;
            idle_.notify_all();
        }
        close(pair[0]);
        return camera;
    }

    void rest() {   // mutex_ held
        busy_ = cancelled_ = false;
        idle_.notify_all();
    }

    // ---- the login window -----------------------------------------------------------------------------------------------------------
    void wait(int fd, bool finger, bool automatic) {
        struct timeval never = {0, 0}, second = {1, 0};   // the plug-in reads at once or is gone
        (void)setsockopt(fd, SOL_SOCKET, SO_RCVTIMEO, &never, sizeof(never));
        (void)setsockopt(fd, SOL_SOCKET, SO_SNDTIMEO, &second, sizeof(second));
        {
            std::unique_lock<std::mutex> lock(mutex_);
            if (finger && fingerUid_ && policy_.armed) {
                // The switch or the last enrolled finger may have been removed since the last manual unlock.
                const uint64_t session = session_;
                const std::string user = vault_.user;
                lock.unlock();
                const uint32_t owner = hooks_.fingerprintOwner(user);
                lock.lock();
                if (session != session_) return (void)event(fd, "off");
                if (owner != fingerUid_) dropFinger();
            }
            const bool useFinger = finger && fingerUid_ && hooks_.consoleUser() == vault_.user;
            if (!armed() || (!policy_.ready() && !useFinger)) {
                (void)event(fd, "off");
                return;
            }
            if (waiter_ >= 0) (void)shutdown(waiter_, SHUT_RDWR);   // authd started the mechanism again: the new one counts
            waiter_ = fd;
            fingerWindow_ = useFinger;
            fingerAutomatic_ = useFinger && automatic;
            ++session_;   // what the camera saw for the last one is not for this one
            if (checking_) {
                again_ = !cancelled_;   // check() starts the next one and says so
                interrupt();
            } else {
                maybeLook(false);
            }
        }
        char buf[64];
        std::string input;
        for (ssize_t n; (n = read(fd, buf, sizeof(buf))) != 0;) {
            if (n < 0 && errno == EINTR) continue;
            if (n < 0 || input.size() + size_t(n) > sizeof(buf)) break;
            input.append(buf, size_t(n));
            if (input.find('\n') == std::string::npos) continue;
            std::unique_lock<std::mutex> lock(mutex_);
            if (waiter_ != fd) break;
            // A tap can already be in flight as the fingerprint button disappears. Keep the face channel open.
            if (input == "finger\n" && finger) scanFinger(lock);
            else if (input == "look\n") maybeLook(true);
            else break;
            input.clear();
        }
        std::unique_lock<std::mutex> lock(mutex_);
        if (waiter_ != fd) return;
        waiter_ = -1;
        fingerWindow_ = false;
        ++session_;
        again_ = false;
        if (checking_) cancel(lock);   // the login window is gone: nobody needs the camera
    }

    void dropFinger() {
        scanPolicy_.pendingWake = false;
        fingerUid_ = 0;
        fingerWindow_ = false;
        if (!policy_.enrolled) endSecret();
    }

    bool fingerReady() const {
        return fingerWindow_ && fingerUid_ && policy_.armed && policy_.displayOn && !policy_.paused() &&
               hooks_.fingerprintLocked(fingerUid_) && hooks_.consoleUser() == vault_.user && !hooks_.lockedOut();
    }

    void ready(bool retry = false) {
        if (waiter_ < 0 || busy_ || scanning_ == session_) return;
        const bool face = policy_.ready();
        const char *name = face ? "ready" : "off";
        if (fingerReady()) name = face ? (retry ? "both_retry" : "both_ready") : (retry ? "finger_retry" : "finger_ready");
        (void)event(waiter_, name);
    }

    // Runs on this login window's socket thread. Never hold mutex_ while waiting for the sensor or OpenDirectory.
    // A replacement window, disconnection, sleep, manual login or any change of owner invalidates the in-flight result.
    void scanFinger(std::unique_lock<std::mutex> &lock) {
        if (busy_ || !armed() || !fingerReady()) return ready();
        const uint64_t session = ++session_;
        const uint32_t uid = fingerUid_;
        const std::string user = vault_.user;
        if (!event(waiter_, "finger_reading")) return;
        scanning_ = session;
        lock.unlock();
        const auto live = [this, session] {
            std::lock_guard<std::mutex> guard(mutex_);
            return fingerLive(session);
        };
        const uint64_t started = nowMs();
        const FingerScan scan = hooks_.fingerprintVerify(uid, live);
        // An opt-out during the scan ends it here, before the password is used. release() asks again after OpenDirectory.
        const bool enabled = live() && hooks_.fingerprintOwner(user) == uid;
        lock.lock();
        if (scanning_ == session) scanning_ = 0;
        if (session_ != session || !fingerLive(session)) {
            if (scanPolicy_.pendingWake && waiter_ >= 0) return maybeLook(false);
            return ready();
        }
        if (!enabled || scan != FingerScan::Match || nowMs() - started >= kMatchHoldMs) {
            if (!enabled || scanPolicy_.shouldPause(scan, kPauseFailures)) {
                dropFinger();
                if (!policy_.enrolled) return;
            }
            return ready(scan != FingerScan::Idle);
        }
        lock.unlock();
        release(session, started, uid);
        lock.lock();
    }

    bool fingerLive(uint64_t session) const {
        if (session_ != session || waiter_ < 0 || !fingerReady()) return false;
        char byte;
        return recv(waiter_, &byte, 1, MSG_DONTWAIT | MSG_PEEK) < 0 && errno == EAGAIN;
    }

    // mutex_ held, nothing running. A tap, or the display that just went on; locking alone does not start it, or it would unlock again.
    void maybeLook(bool asked) {
        const bool had = policy_.armed;
        if (!armed() && had) return;   // it has said "off"
        // Consume one wake, never a retry. The plug-in sends its usual
        // request so we never block the IOKit notification thread here.
        if (!asked && scanPolicy_.pendingWake && scanning_) return;  // let the old socket finish cancelling first
        if (!asked && !busy_ && scanPolicy_.pendingWake &&
            scanPolicy_.takeWake(fingerAutomatic_, policy_.wakePending(nowMs()), fingerReady())) {
            policy_.started();
            (void)event(waiter_, "finger_wake");
            return;
        }
        if (busy_ || scanning_ == session_ || !policy_.mayStart(hooks_.lockedOut()) || !(asked || policy_.wakePending(nowMs()))) return ready();
        policy_.started();
        busy_ = checking_ = true;
        try {
            std::thread(&FaceService::check, this, centre_, session_).detach();
        } catch (const std::system_error &) {
            busy_ = checking_ = false;
            return;
        }
        (void)event(waiter_, "looking");
    }

    void check(Embedding enrolled, uint64_t session) {
        const uint64_t begun = nowMs();
        Check check(enrolled);
        Verdict verdict = Verdict::Going;
        uint32_t quarters = 0;
        const bool camera = runHelper("check", kCheckMs, [&](uint32_t kind, const std::vector<uint8_t> &body, uint64_t ms) {
            if (kind != kPacketLook) return false;
            LookPacket look;
            memcpy(&look, body.data(), sizeof(look));
            if (Look(look.look) == Look::Good && !normalise(look.embedding)) return true;
            if (Look(look.look) == Look::Good) quarters = look.quarters | 4;
            verdict = check.feed(Look(look.look), look.embedding, ms);
            return verdict == Verdict::Going;
        });
        if (verdict == Verdict::Going) verdict = check.end();
        {
            std::lock_guard<std::mutex> lock(mutex_);
            // A check that was cut short opens nothing. Its wrong faces count: the power button must not make them free.
            const bool stale = cancelled_ || session != session_;
            if (stale && verdict == Verdict::Match) verdict = Verdict::Nobody;
            if (quarters) quarters_ = quarters & 3;
            if (policy_.finished(verdict, nowMs())) {
                ++session_;
                password_.wipe();
                os_log(OS_LOG_DEFAULT, "[piano-unlockd] face: paused until the next PIN, pattern or password");
                hooks_.changed();
            }
            os_log(OS_LOG_DEFAULT, "[piano-unlockd] face: %{public}s after %llu ms",
                   !camera ? "no camera" : verdict == Verdict::Match ? "match" : verdict == Verdict::Wrong ? "not the enrolled face" : "no clear face",
                   nowMs() - begun);
            checking_ = false;
            rest();
            const bool again = again_;
            again_ = false;
            if (again && waiter_ >= 0) maybeLook(true);
            else if (verdict != Verdict::Match) ready();
        }
        if (verdict == Verdict::Match) release(session);
    }

    // Everything that must be true for the password to go out. Before OpenDirectory is asked, and again after it: it takes its time.
    bool mayRelease(uint64_t session, bool finger) {
        return session == session_ && waiter_ >= 0 && policy_.displayOn && !hooks_.lockedOut() && armed() &&
               (finger ? fingerLive(session) : policy_.ready());
    }

    void release(uint64_t session, uint64_t fingerStarted = 0, uint32_t uid = 0) {
        const bool finger = uid != 0;
        std::string user, password;
        uint64_t matched;
        {
            std::lock_guard<std::mutex> lock(mutex_);
            matched = finger ? fingerStarted : policy_.matchedAt;
            if (!mayRelease(session, finger) || (!finger && !policy_.takeMatch(nowMs()))) return ready();
            user = vault_.user, password = password_.copy();
        }
        const PasswordIs is = hooks_.verify(user, password);   // not under the lock
        const bool enabled = !finger || (nowMs() - matched < kMatchHoldMs && hooks_.fingerprintOwner(user) == uid);
        std::string line;
        if (is == PasswordIs::Right && enabled) {
            std::string escaped = piano_unlock::json_detail::escape(password);
            line.reserve(escaped.size() + 6 * user.size() + 96);
            line += finger ? "{\"ok\":true,\"event\":\"finger_match\"" : "{\"ok\":true,\"event\":\"match\"";
            line += ",\"username\":\"" + piano_unlock::json_detail::escape(user) + "\",\"password\":\"";
            line += escaped;
            line += "\"}\n";
            piano_unlock::secureZeroString(escaped);
        }
        {
            std::lock_guard<std::mutex> lock(mutex_);
            if (is == PasswordIs::Wrong && password_.is(password)) endSecret();   // not a newer one that came meanwhile
            else if (!enabled && session_ == session) {
                dropFinger();
                if (policy_.enrolled) ready();
            } else if (is == PasswordIs::Right && enabled && mayRelease(session, finger) && nowMs() - matched < kMatchHoldMs) {
                if (finger) scanPolicy_ = {};
                (void)send(waiter_, line.data(), line.size());
            } else ready(finger);
        }
        piano_unlock::secureZeroString(password);
        piano_unlock::secureZeroString(line);
    }

    // ---- recording and deleting ----------------------------------------------------------------------------------------------------
    void enroll(int fd, const Caller &caller, const std::string &password) {
        // The cheap questions first: a stranger's process does not even get its guess at the password looked at.
        if (!mayAsk(Ask::Enroll, caller.may, caller.consoleUser, true)) return refuse(fd, "unauthorized");
        VaultState vault;
        if (!hooks_.vault(vault) || vault.user != caller.username) return refuse(fd, "pin_first");
        if (!mayAsk(Ask::Enroll, caller.may, caller.consoleUser, hooks_.verify(caller.username, password) == PasswordIs::Right))
            return refuse(fd, "invalid_macos_password");
        {
            std::lock_guard<std::mutex> lock(mutex_);
            if (busy_ || !policy_.displayOn) return refuse(fd, "busy");
            if (hooks_.consoleUser() != caller.username) return refuse(fd, "user_changed");
            busy_ = true;
            recording_ = caller.username, userLeft_ = false;
        }
        Enrolment enrolment;
        bool done = false, open = event(fd, "looking");
        const bool camera = open && runHelper("enroll", kEnrollMs, [&](uint32_t kind, const std::vector<uint8_t> &body, uint64_t ms) {
            if (kind == kPacketPreview) {
                PreviewPacket p;
                memcpy(&p, body.data(), sizeof(p));
                if (!previewFits(p, uint32_t(body.size()))) return false;
                char line[256];
                snprintf(line, sizeof(line), ",\"bytes\":%u,\"width\":%u,\"height\":%u,\"look\":%u,\"x\":%.4f,\"y\":%.4f,\"w\":%.4f,\"h\":%.4f",
                         p.width * p.height * 3, p.width, p.height, p.look, double(p.x), double(p.y), double(p.w), double(p.h));
                open = event(fd, "preview", line) && send(fd, body.data() + sizeof(p), body.size() - sizeof(p));
                return open && !done;
            }
            LookPacket look;
            memcpy(&look, body.data(), sizeof(look));
            if (Look(look.look) == Look::Good && !normalise(look.embedding)) return true;
            const Enrolment::Step step = enrolment.feed(Look(look.look), look.embedding, ms);
            done = step == Enrolment::Step::Done;
            if (step == Enrolment::Step::Another) open = event(fd, "another");
            else if (step != Enrolment::Step::Wait) open = event(fd, "kept", ",\"count\":" + std::to_string(enrolment.faces().size()));
            return open;
        });
        const char *error = !camera ? "camera" : !done ? "not_seen" : nullptr;
        {
            std::lock_guard<std::mutex> lock(mutex_);
            // The recording took up to a minute: the one it is stored for must still be the console's user and the vault's owner.
            VaultState now;
            if (userLeft_ || hooks_.consoleUser() != caller.username || !hooks_.vault(now) || !(now == vault)) error = "user_changed";
            else if (cancelled_) error = "cancelled";
            Templates next = {caller.username, enrolment.faces()};
            Embedding mean;
            if (!error && !(centre(next.faces, mean) && hooks_.save(serializeTemplates(next)))) error = "not_saved";
            if (!error) {
                templates_ = std::move(next), centre_ = mean;
                policy_.enrolled = true;
                endSecret();   // the last face's
                if (password_.set(password)) vault_ = vault, policy_.secretAccepted();
            }
            recording_.clear();
            rest();
        }
        os_log(OS_LOG_DEFAULT, "[piano-unlockd] face: %{public}s", error ? "recording ended without a face" : "a face was recorded");
        if (error) return refuse(fd, error);
        hooks_.changed();
        (void)event(fd, "done");
    }

    void forget() {
        std::unique_lock<std::mutex> lock(mutex_);
        endSecret();
        cancel(lock);
        hooks_.remove();
        templates_ = {}, centre_ = {};
        policy_.enrolled = false, policy_.failures = 0;
        os_log(OS_LOG_DEFAULT, "[piano-unlockd] face: deleted");
        hooks_.changed();
    }

    const Hooks hooks_;
    std::mutex mutex_;
    std::condition_variable idle_;
    Policy policy_;
    Templates templates_;
    Embedding centre_{};
    LockedSecret password_;        // of vault_.user, while policy_.armed
    VaultState vault_;             // the vault it came with
    uint32_t fingerUid_ = 0;
    piano_fingerprint::ScanPolicy scanPolicy_;
    bool fingerWindow_ = false;
    bool fingerAutomatic_ = false;
    uint64_t scanning_ = 0;         // session with a finger scan in progress, or zero
    uint64_t session_ = 0;
    int waiter_ = -1;              // the login window's connection; its own thread closes it
    pid_t helper_ = -1;            // to be killed; -1 from then on
    bool helperLives_ = false;     // until it is reaped: then the camera is off
    bool busy_ = false;            // a check or a recording runs
    bool checking_ = false;
    bool cancelled_ = false;       // it was told to stop
    bool again_ = false;           // a new login window came during a check: it gets a check of its own
    std::string recording_;        // whose face is being recorded
    bool userLeft_ = false;        // the console went to somebody else meanwhile
    uint32_t quarters_ = 0;
};

} // namespace piano_face
