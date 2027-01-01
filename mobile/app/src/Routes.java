package io.redawn.gate;

import java.io.ByteArrayOutputStream;
import java.io.InputStream;
import java.net.HttpURLConnection;
import java.net.URI;
import java.net.URL;
import java.net.Proxy;
import java.nio.charset.StandardCharsets;
import java.util.Locale;

final class Routes {
    private Routes() {}

    // A full /gate/ CasaOS bookmark is accepted, but Gate serves its API at the web root.
    static String origin(String raw, boolean local) {
        String value = raw.trim();
        if (value.isEmpty()) return "";
        if (!value.contains("://")) {
            boolean ip = value.matches("[0-9.]+(:[0-9]+)?(/.*)?");
            boolean tls = value.matches("[^/]+:443(/.*)?") || !ip && !local;
            value = (tls ? "https://" : "http://") + value;
        }
        URI u = URI.create(value);
        String path = u.getRawPath();
        if (u.getRawQuery() != null || u.getRawFragment() != null || path == null ||
            !path.matches("(|/|/(gate|mirror|login)/?)")) throw new IllegalArgumentException();
        String result = authority(u);
        String host = u.getHost().toLowerCase(Locale.ROOT);
        if (host.matches("[\\d.]+")) {
            String[] parts = host.split("\\.", -1);
            if (parts.length != 4) throw new IllegalArgumentException();
            for (String part : parts) {
                if (!part.matches("0|[1-9][0-9]{0,2}") || Integer.parseInt(part)>255)
                    throw new IllegalArgumentException();
            }
            int a = Integer.parseInt(parts[0]), b = Integer.parseInt(parts[1]);
            if (a==0 || a==127 || a>=224 || (a==169 && b==254)) throw new IllegalArgumentException();
            if (local && !(a==10 || a==172 && b>=16 && b<=31 || a==192 && b==168))
                throw new IllegalArgumentException();
        } else {
            if (!host.matches("[a-z0-9][a-z0-9.\\-]*[a-z0-9]") || host.endsWith(".localhost") ||
                !(host.contains(".")) || (local && !host.endsWith(".local"))) throw new IllegalArgumentException();
        }
        return result;
    }

    private static String authority(URI u) {
        String scheme = u.getScheme();
        if (scheme == null || u.getHost() == null || u.getRawUserInfo()!=null ||
            u.getRawAuthority().endsWith(":") || u.getPort()==0 || u.getPort()>65535)
            throw new IllegalArgumentException();
        scheme = scheme.toLowerCase(Locale.ROOT);
        if (!(scheme.equals("http") || scheme.equals("https"))) throw new IllegalArgumentException();
        int port = u.getPort();
        boolean standard = port<0 || port==(scheme.equals("https") ? 443 : 80);
        return scheme + "://" + u.getHost().toLowerCase(Locale.ROOT) + (standard ? "" : ":"+port);
    }

    static boolean same(String base, String url) {
        try {return !base.isEmpty() && base.equals(authority(URI.create(url)));}
        catch (RuntimeException invalid) {return false;}
    }

    // Do not involve the WebView cookie jar. Identify a Gate by its JSON contract, including older deployments.
    static boolean check(String address, int timeout) {
        if (address.isEmpty()) return false;
        try {
            String access = get(address+"/api/access-status?client=probe","application/json",timeout);
            String compact = access.replaceAll("\\s+","");
            if(compact.equals("{\"gate\":1,\"ok\":true}") || compact.equals("{\"ok\":true,\"gate\":1}")) return true;
            if (!compact.equals("{\"ok\":true}")) return false;
            String policy = get(address+"/api/auth/challenge?status=1","application/json",timeout).replaceAll("\\s+","");
            if (!policy.startsWith("{") || !policy.endsWith("}")) return false;
            for (String key:new String[]{"captcha_enabled","captcha_required","setup_required"}) {
                if (!policy.matches(".*[,{]\""+key+"\":(true|false)[,}].*")) return false;
            }
            return true;
        } catch (Exception unavailable) { return false; }
    }

    private static String get(String url, String type, int timeout) throws Exception {
        HttpURLConnection c = (HttpURLConnection)new URL(url).openConnection(Proxy.NO_PROXY);
        c.setConnectTimeout(timeout);
        c.setReadTimeout(timeout);
        c.setInstanceFollowRedirects(false);
        c.setUseCaches(false);
        c.setRequestProperty("Accept", type);
        c.setRequestProperty("Cache-Control", "no-cache");
        try {
            if (c.getResponseCode()!=200 || c.getContentType()==null ||
                !c.getContentType().split(";")[0].trim().equalsIgnoreCase(type)) return "";
            try (InputStream in = c.getInputStream()) {
                ByteArrayOutputStream buf = new ByteArrayOutputStream();
                byte[] chunk = new byte[2048];
                int n;
                while ((n=in.read(chunk))>0) {
                    if (buf.size()+n>32768) return "";
                    buf.write(chunk,0,n);
                }
                return new String(buf.toByteArray(), StandardCharsets.UTF_8);
            }
        } finally { c.disconnect(); }
    }

    // A learned address can only replace the IPv4 part. The phone owns the protocol and TCP port.
    static String candidate(String local, String hint) {
        if (hint == null || !hint.matches("[0-9.]{7,15}")) return "";
        try {
            URI u = URI.create(local.isEmpty() ? "http://192.168.1.1:15000" : local);
            if (!u.getHost().matches("[0-9.]+")) return "";
            return origin(u.getScheme()+"://"+hint+(u.getPort()<0?"":":"+u.getPort()),true);
        } catch (RuntimeException invalid) { return ""; }
    }

    static boolean wantLAN(String mode, boolean localTransport, boolean onLink, boolean configured) {
        return localTransport && (mode.equals("lan") || mode.equals("auto") && (onLink || configured));
    }

    static boolean matches(String remote, String local, int prefix) {
        if (prefix<=0 || prefix>32 || !local.matches("[\\d.]+") || !remote.matches("[\\d.]+")) return false;
        String[] r=remote.split("\\."), l=local.split("\\.");
        if (r.length!=4 || l.length!=4) return false;
        for (int i=0;i<4 && prefix>0;i++,prefix-=8) {
            int shift=Math.max(0,8-prefix);
            if ((Integer.parseInt(r[i])>>shift)!=(Integer.parseInt(l[i])>>shift)) return false;
        }
        return true;
    }

    static final class Selector {
        private String active="", candidate="";
        private int observations;
        void reset() { active=candidate=""; observations=0; }
        String sample(boolean lan, boolean relay) {
            String best = lan ? "lan" : relay ? "relay" : "";
            if (best.equals(active)) { observations=0; candidate=""; return active; }
            if (!best.equals(candidate)) { candidate=best; observations=0; }
            if (++observations>=2 || active.isEmpty()) { active=best; observations=0; candidate=""; }
            return active;
        }
    }
}
