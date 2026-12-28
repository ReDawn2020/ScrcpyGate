/* The server determines when verification and lockout are required. */
(function () {
    var pwd = document.getElementById('password');
    var toggle = document.getElementById('pwd-toggle');
    if (pwd && toggle) {
        toggle.addEventListener('click', function () {
            var show = pwd.type === 'password';
            pwd.type = show ? 'text' : 'password';
            toggle.setAttribute('aria-pressed', show ? 'true' : 'false');
            toggle.setAttribute('aria-label', show ? '隐藏密码' : '显示密码');
            var svgs = toggle.querySelectorAll('svg');
            if (svgs.length > 1) {
                svgs[0].classList.toggle('hidden', show);
                svgs[1].classList.toggle('hidden', !show);
            }
        });
    }
    var theme = document.getElementById('theme-select');
    try { var savedT = localStorage.getItem('scrcpygate-theme'); if (savedT) { document.documentElement.classList.toggle('dark', savedT === 'dark'); if (theme) theme.value = savedT; } } catch (e) {}
    if (theme) {
        theme.addEventListener('change', function () {
            var v = theme.value;
            var root = document.documentElement;
            if (v === 'dark') {
                root.classList.add('dark');
                try { localStorage.setItem('scrcpygate-theme', 'dark'); } catch (e) {}
            } else if (v === 'light') {
                root.classList.remove('dark');
                try { localStorage.setItem('scrcpygate-theme', 'light'); } catch (e) {}
            } else {
                var prefersDark = window.matchMedia && window.matchMedia('(prefers-color-scheme: dark)').matches;
                root.classList.toggle('dark', !!prefersDark);
                try { localStorage.setItem('scrcpygate-theme', prefersDark ? 'dark' : 'light'); } catch (e) {}
            }
        });
    }

    var captchaEl = document.getElementById('login-captcha');
    var captchaState = document.getElementById('login-captcha-state');
    var verifyButton = document.getElementById('login-captcha-verify');
    var verifyLabel = document.getElementById('login-captcha-label');
    var lockBanner = document.getElementById('login-lock-banner');
    var lockCountdown = document.getElementById('login-lock-countdown');
    var captcha = { armed: false, busy: false };
    var lockUntilMs = 0, generation = 0, proofController = null, expiryTimer = null;
    var proof = { user: null, promise: null, value: null, expiresAtMs: 0 };
    var statusRevision = 0, countdownTimer = null;
    var proofTime = document.getElementById('login-proof-time');
    var submitButton = document.getElementById('login-submit');
    var warning = document.getElementById('login-context-warning');
    var canVerify = !!(window.isSecureContext && window.crypto && window.crypto.subtle);
    var httpVerification = false;
    var checking = true, setup = false, needsCode = false, minLength = 0;
    var confirmPwd = document.getElementById('confirm-password');
    var setupCode = document.getElementById('setup-code');
    var pwdHint = document.getElementById('setup-password-hint');
    function configureSetup(payload) {
        setup = payload.setup_required === true;
        needsCode = setup && payload.setup_code_required === true;
        minLength = setup ? Number(payload.min_password_length) || 0 : 0;
        document.querySelector('main').classList.toggle('login-setup', setup);
        document.getElementById('login-title').textContent = setup ? t('创建管理员账号') : 'ScrcpyGate';
        document.getElementById('login-subtitle').textContent = t(setup ? '首次使用 ScrcpyGate，请设置管理员用户名和密码。' : '远程投屏控制台');
        document.getElementById('password-label').textContent = t(setup ? '新密码' : '密码');
        pwd.autocomplete = setup ? 'new-password' : 'current-password';
        pwdHint.hidden = !minLength;
        pwdHint.textContent = minLength ? t('密码至少需要 {n} 个字符。').replace('{n}', minLength) : '';
        if (minLength) pwd.setAttribute('aria-describedby', pwdHint.id);
        else pwd.removeAttribute('aria-describedby');
        document.getElementById('setup-confirm-group').hidden = confirmPwd.disabled = !setup;
        document.getElementById('setup-code-group').hidden = setupCode.disabled = !needsCode;
        document.getElementById('setup-code-hint').textContent = t('请从服务器数据目录的 admin_setup_code.txt 读取初始化码。');
        if (!setup) confirmPwd.value = '';
        if (!needsCode) setupCode.value = '';
    }
    function updateSubmit() {
        var locked = lockUntilMs > Date.now();
        var working = verifyButton.dataset.state === 'working';
        submitButton.disabled = checking || locked || working || captcha.busy;
        submitButton.setAttribute('aria-busy', String(checking || working || captcha.busy));
        submitButton.textContent = t(checking ? '正在检查…' : locked ? '已封禁' : captcha.busy ? (setup ? '正在创建…' : '登录中…') : working ? '正在验证…' : setup ? '创建并登录' : '登录');
    }
    function t(text) { return window.ScrcpyGateI18n ? window.ScrcpyGateI18n.t(text) : text; }
    function fmtCountdown(ms) {
        var total = Math.max(0, Math.ceil(ms / 1000));
        return Math.floor(total / 60) + ':' + String(total % 60).padStart(2, '0');
    }
    function state(kind, label, detail) {
        verifyButton.dataset.state = kind;
        verifyButton.setAttribute('aria-busy', String(kind === 'working'));
        verifyButton.setAttribute('aria-disabled', String(kind === 'working' || kind === 'verified' || lockUntilMs > Date.now()));
        verifyLabel.textContent = t(label);
        captchaState.textContent = t(detail);
        proofTime.hidden = kind !== 'verified';
        refreshCountdown();
        updateSubmit();
    }
    function currentUsername() { return document.getElementById('username').value.trim(); }
    function armCaptcha() {
        captcha.armed = true;
        captchaEl.hidden = false;
        if (!proof.promise && !proofFresh(currentUsername())) {
            state('idle', '点击开始验证', '验证在本机完成，无需拖动或识图。');
        }
    }
    function unarmCaptcha() {
        captcha.armed = false;
        captchaEl.hidden = true;
        invalidateProof();
    }
    function paintProof() {
        if (proofTime.hidden) return;
        var value = t('剩余') + ' ' + fmtCountdown(proof.expiresAtMs - Date.now() - 1000);
        if (proofTime.textContent !== value) proofTime.textContent = value;
    }
    function paintLock() {
        var remaining = lockUntilMs - Date.now();
        if (remaining > 0) {
            lockBanner.hidden = false;
            var countdown = fmtCountdown(remaining);
            if (lockCountdown.textContent !== countdown) lockCountdown.textContent = countdown;
        } else if (lockUntilMs) {
            lockBanner.hidden = true;
            lockUntilMs = 0;
            updateSubmit();
            syncStatus();
        }
    }
    function refreshCountdown() {
        clearTimeout(countdownTimer);
        if (document.hidden) return;
        paintLock();
        paintProof();
        if (lockUntilMs || !proofTime.hidden) countdownTimer = setTimeout(refreshCountdown, 1000);
    }
    document.addEventListener('visibilitychange', refreshCountdown);
    function applyLock(ms) {
        lockUntilMs = Date.now() + ms;
        unarmCaptcha();
        var error = document.getElementById('login-error');
        error.style.display = 'none';
        error.textContent = '';
        warning.hidden = true;
    }
    async function syncStatus() {
        var revision = ++statusRevision;
        httpVerification = false;
        checking = true;
        updateSubmit();
        var controller = new AbortController();
        var timeout = setTimeout(function () { controller.abort(); }, 10000);
        try {
            var response = await fetch('/api/auth/challenge?status=1', { credentials: 'same-origin', cache: 'no-store', signal: controller.signal });
            if (!response.ok) return;
            var payload = await response.json();
            if (revision !== statusRevision || captcha.busy) return;
            configureSetup(payload);
            if (payload.locked) return applyLock(payload.locked.retry_after_ms);
            httpVerification = payload.http_verification === true && window.location.protocol === 'http:';
            warning.hidden = canVerify || (!payload.captcha_enabled && !httpVerification);
            if (!warning.hidden) warning.textContent = t(httpVerification
                ? '当前使用明文 HTTP，密码和会话可能泄露。建议改用 HTTPS。'
                : '人机验证需要 HTTPS；本地测试请使用 localhost 或 SSH 隧道。');
            if (payload.captcha_required) armCaptcha();
            else unarmCaptcha();
        } catch (_) {
            // The login endpoint rechecks policy even if status is unavailable.
        } finally {
            clearTimeout(timeout);
            if (revision === statusRevision) { checking = false; updateSubmit(); }
        }
    }
    function proofFresh(name) {
        return !!proof.value && proof.user === name && Date.now() < proof.expiresAtMs - 1000;
    }
    function invalidateProof() {
        generation += 1;
        clearTimeout(expiryTimer);
        if (proofController) proofController.abort();
        proofController = null;
        proof = { user: null, promise: null, value: null, expiresAtMs: 0 };
        state('idle', '点击开始验证', '验证在本机完成，无需拖动或识图。');
    }
    async function fetchChallenge(user, signal) {
        // Direct bounded fetch allows aborting issuance on username edits.
        var response = await fetch('/api/auth/challenge?user=' + encodeURIComponent(user), {
            credentials: 'same-origin', cache: 'no-store', signal: signal
        });
        if (!response.ok) {
            var error = new Error(response.status === 429 ? '验证请求过于频繁，请稍后重试。' : '验证服务暂不可用，请重试。');
            throw error;
        }
        return response.json();
    }
    async function solveChallenge(challenge, signal, allowHttp) {
        if (challenge.provider !== 'builtin') throw new Error('验证组件加载失败，请刷新页面重试。');
        return window.ScrcpyGatePow.solve(challenge, null, { signal: signal, allowHttp: allowHttp });
    }
    function encodeProof(value) {
        var bytes = new TextEncoder().encode(JSON.stringify(value));
        if (bytes.length > 6144) throw new Error('验证未完成，请重试。');
        return btoa(Array.from(bytes, function (byte) { return String.fromCharCode(byte); }).join(''));
    }
    function startProof() {
        var name = currentUsername();
        if (captcha.busy || lockUntilMs > Date.now() || proof.promise || proofFresh(name)) return;
        if (!name) { state('error', '点击开始验证', '请先输入用户名，再点击验证。'); document.getElementById('username').focus(); return; }
        invalidateProof();
        var token = generation, controller = new AbortController(), started = performance.now();
        proofController = controller;
        proof.user = name;
        document.getElementById('login-error').style.display = 'none';
        state('working', '正在验证…', '请稍候，正在完成安全验证。');
        var timer = setTimeout(function () { controller.abort(); }, 35000);
        var abortPromise = new Promise(function (_, reject) {
            controller.signal.addEventListener('abort', function () { reject(new DOMException('Cancelled', 'AbortError')); }, { once: true });
        });
        var work = Promise.resolve().then(function () {
            if (!canVerify && !httpVerification) {
                throw new Error('人机验证需要 HTTPS；本地测试请使用 localhost 或 SSH 隧道。');
            }
            return fetchChallenge(name, controller.signal);
        }).then(async function (payload) {
            if (token !== generation) return null;
            if (payload.locked) { applyLock(payload.locked.retry_after_ms); return null; }
            if (!payload.challenge && payload.captcha_required === false) { unarmCaptcha(); return null; }
            var challenge = payload.challenge;
            if (!challenge || challenge.version !== 1) throw new Error('验证组件加载失败，请刷新页面重试。');
            // Account for network time without relying on matching client and server clocks.
            var deadline = payload.expires_in_ms == null ? Number(challenge.expires_at) * 1000
                : Date.now() + Number(payload.expires_in_ms) - (performance.now() - started);
            var lifetime = deadline - Date.now() - 1000;
            if (!(lifetime > 0)) throw new Error('验证已过期，请重新验证。');
            expiryTimer = setTimeout(function () {
                if (token !== generation) return;
                invalidateProof();
                state('expired', '重新验证', '验证已过期，请重新验证。');
            }, lifetime);
            var result = await solveChallenge(challenge, controller.signal, httpVerification && payload.http_verification === true);
            // Give the spinner/check transition enough time to be understood.
            await new Promise(function (resolve) { setTimeout(resolve, Math.max(0, 300 - (performance.now() - started))); });
            if (token !== generation || controller.signal.aborted) return null;
            if (!result || result.solution === undefined) throw new Error('验证未完成，请重试。');
            proof.expiresAtMs = deadline;
            if (proof.expiresAtMs <= Date.now() + 1000) throw new Error('验证已过期，请重新验证。');
            proof.value = encodeProof({ challenge: challenge, solution: result.solution });
            state('verified', '验证已就绪', setup ? '验证完成，请创建管理员账号。' : '按回车或点击登录继续');
            if (document.activeElement === verifyButton) submitButton.focus({preventScroll:true});
            return proof.value;
        });
        proof.promise = Promise.race([work, abortPromise]).catch(function (error) {
            if (token !== generation) return;
            clearTimeout(expiryTimer);
            proof.value = null;
            var message = error.name === 'AbortError' || error.message === 'proof_of_work_timeout'
                ? '验证耗时过长，请重试。' : /^proof_of_work_|webcrypto_/.test(error.message)
                    ? '验证失败，请重试。' : error.message;
            state('error', '重新验证', message || '验证失败，请重试。');
        }).finally(function () {
            clearTimeout(timer);
            if (token === generation) proof.promise = null;
        });
    }
    verifyButton.addEventListener('click', startProof);
    window.addEventListener('pagehide', function () {
        statusRevision += 1;
        invalidateProof();
        clearTimeout(countdownTimer);
    });

    function codeOf(err) {
        var payload = err && err.detail && err.detail.payload;
        return payload && (payload.code || payload.errorCode || payload.error_code);
    }

    var form = document.getElementById('login-form');
    if (form) {
        form.addEventListener('submit', function (event) {
            event.preventDefault();
            if (checking || captcha.busy) return;
            var username = document.getElementById('username');
            var password = document.getElementById('password');
            var error = document.getElementById('login-error');
            var name = username ? username.value.trim() : '';
            var secret = password ? password.value : '';
            var remember = document.getElementById('login-remember');
            var keepLogin = !!(remember && remember.checked);
            var loginAccepted = false;
            var refreshPolicy = false;
            if (!name || !secret) {
                if (error) { error.textContent = '请输入用户名和密码'; error.style.display = ''; }
                if (username && !name) { username.focus(); }
                return;
            }
            if (!window.ScrcpyGateApi) {
                if (error) { error.textContent = '认证服务不可用'; error.style.display = ''; }
                return;
            }
            if (lockUntilMs > Date.now()) {
                if (error) { error.textContent = '登录已暂时封禁，剩余 ' + fmtCountdown(lockUntilMs - Date.now()); error.style.display = ''; }
                return;
            }
            function invalid(field, message) {
                error.textContent = t(message);
                error.style.display = '';
                field.focus();
            }
            if (setup && Array.from(secret).length < minLength) return invalid(pwd, pwdHint.textContent);
            if (setup && confirmPwd.value !== secret) return invalid(confirmPwd, '两次输入的新密码不一致');
            if (needsCode && !setupCode.value.trim()) return invalid(setupCode, '请输入一次性初始化码。');
            if (captcha.armed && !proofFresh(name)) {
                armCaptcha();
                if (error) { error.textContent = t('请先点击验证按钮，完成验证后再登录。'); error.style.display = ''; }
                verifyButton.focus();
                return;
            }
            if (error) { error.style.display = 'none'; }
            captcha.busy = true;
            updateSubmit();

            function attempt(proofPayload) {
                var body = { username: name, password: secret, remember: keepLogin, proof: proofPayload || undefined };
                if (setup) {
                    body.setup = true;
                    body.confirm_password = confirmPwd.value;
                    if (needsCode) body.setup_code = setupCode.value.trim();
                }
                return window.ScrcpyGateApi.configured('auth.login', { body: body });
            }

            statusRevision += 1;
            attempt(proofFresh(name) ? proof.value : null)
                .then(function (login) {
                    // A successful login response is not enough when the browser rejects
                    // a Secure cookie on a direct HTTP test URL. Verify the session before
                    // navigating so the user gets an actionable error instead of a redirect loop.
                    loginAccepted = true;
                    if (setup) configureSetup({});
                    return window.ScrcpyGateApi.configured('session.current').then(function (current) {
                        if (!current || !current.user || !login || !login.user ||
                            login.user.username !== name || current.user.username !== name ||
                            !login.csrf_token || current.csrf_token !== login.csrf_token) {
                            var mismatch = new Error('Session changed');
                            mismatch.code = 'SESSION_CHANGED';
                            throw mismatch;
                        }
                        return current;
                    });
                })
                .then(function (login) {
                    var user = login && login.user || {};
                    var expirationState = String(user.expiration_state || '').toLowerCase();
                    var showExpiryNotice = expirationState === 'expiring' || expirationState === 'expired';
                    window.location.replace(user.must_change_password
                        ? '/mirror?password_change=1'
                        : (user.password_reminder_pending && !showExpiryNotice ? '/mirror?password_reminder=1' : '/mirror'));
                })
                .catch(function (err) {
                    var status = Number(err && err.detail && err.detail.status) || 0;
                    var code = codeOf(err);
                    var payload = err && err.detail && err.detail.payload;
                    if (code === 'RATE_LIMITED' || status === 429) {
                        var retry = err && err.detail && err.detail.retryAfterMs;
                        if (retry) applyLock(retry);
                        else {
                            unarmCaptcha();
                            error.textContent = t('登录尝试次数过多，请稍后再试。');
                            error.style.display = '';
                        }
                    } else if (code === 'CAPTCHA_REQUIRED' || code === 'CAPTCHA_INVALID') {
                        if (error) { error.textContent = t('请先点击验证按钮，完成验证后再登录。'); error.style.display = ''; }
                        invalidateProof();
                        armCaptcha();
                    } else if (code === 'SETUP_CLOSED') {
                        refreshPolicy = true;
                        configureSetup({});
                        pwd.value = '';
                        invalidateProof();
                        invalid(username, '初始化已完成，请使用已有账号登录。');
                    } else if (code === 'SETUP_CODE_INVALID' || code === 'SETUP_INVALID') {
                        refreshPolicy = true;
                        invalidateProof();
                        if (code === 'SETUP_CODE_INVALID' && needsCode) {
                            setupCode.value = '';
                            invalid(setupCode, '初始化码无效，请检查后重试。');
                        } else {
                            invalid(username, '请检查用户名和密码是否符合要求。');
                        }
                    } else if (code === 'AUTH_INVALID') {
                        var failures = payload && payload.failures;
                        var lockAfter = payload && payload.lock_after;
                        if (error) {
                            error.textContent = t('用户名或密码错误');
                            if (typeof failures === 'number' && lockAfter && payload.lockout_seconds) {
                                error.textContent += ' (' + failures + '/' + lockAfter + ') · ' +
                                    t('达到上限后锁定') + ' ' + fmtCountdown(payload.lockout_seconds * 1000);
                            }
                            error.style.display = '';
                        }
                        // 只有服务端明确要求时才显示验证码（登录保护可能被管理员关闭）。
                        if (payload && payload.captcha_required === false) unarmCaptcha();
                        else { invalidateProof(); armCaptcha(); }
                    } else if (loginAccepted && (!status || (err && err.code === 'SESSION_CHANGED'))) {
                        if (error) {
                            error.textContent = err && err.code === 'SESSION_CHANGED'
                                ? t('登录账户或会话已变化，请重新登录')
                                : t('暂时无法确认登录状态，请检查网络后刷新');
                            error.style.display = '';
                        }
                    } else if (loginAccepted) {
                        if (error) {
                            error.textContent = status === 401 && window.location.protocol === 'http:'
                                ? '登录成功，但当前 HTTP 地址无法建立安全会话，请使用 HTTPS 地址'
                                : status === 401
                                    ? '登录成功，但会话未建立，请刷新后重试'
                                    : '登录成功，但会话验证失败，请刷新后重试';
                            error.style.display = '';
                        }
                    } else {
                        if (error) {
                            error.textContent = window.ScrcpyGateApi.errorMessage(err);
                            error.style.display = '';
                        }
                    }
                })
                .finally(function () {
                    captcha.busy = false;
                    if (refreshPolicy) syncStatus();
                    else updateSubmit();
                });
        });
    }

    // Changing accounts cancels work; it never silently starts more CPU work.
    document.getElementById('username').addEventListener('input', function () {
        invalidateProof();
        if (captcha.armed) armCaptcha();
    });

    syncStatus();
    window.addEventListener('pageshow', function (event) {
        if (event.persisted) { refreshCountdown(); syncStatus(); }
    });
})();
