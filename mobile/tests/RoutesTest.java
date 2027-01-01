package io.redawn.gate;

import java.net.InetSocketAddress;
import com.sun.net.httpserver.HttpServer;
import com.sun.net.httpserver.HttpExchange;
import java.io.IOException;
import java.nio.charset.StandardCharsets;
import java.util.concurrent.atomic.AtomicBoolean;

public class RoutesTest {
    static int count;
    static void expect(Object actual, Object wanted) {
        if (!java.util.Objects.equals(actual, wanted)) throw new AssertionError("got " + actual + ", expected " + wanted);
        count++;
    }
    static void invalid(String url, boolean local) {
        try { Routes.origin(url,local); throw new AssertionError("accepted " + url); }
        catch (IllegalArgumentException ok) { count++; }
    }
    static void reply(HttpExchange x, int status, String type, String text) throws IOException {
        x.getResponseHeaders().add("Content-Type", type);
        byte[] bytes = text.getBytes(StandardCharsets.UTF_8);
        x.sendResponseHeaders(status, bytes.length);
        x.getResponseBody().write(bytes);
        x.close();
    }
    public static void main(String[] args) throws Exception {
        expect(Routes.origin("http://arpi.local:15000/gate/",true), "http://arpi.local:15000");
        expect(Routes.origin("192.168.23.9:5000",true), "http://192.168.23.9:5000");
        expect(Routes.origin("Gate.example.com:443/mirror",false), "https://gate.example.com");
        expect(Routes.origin("http://10.35.88.1/gate/",true), "http://10.35.88.1");
        expect(Routes.origin("http://example.com:8080/login",false), "http://example.com:8080");
        expect(Routes.origin("",false), "");
        expect(Routes.origin("redawn.example",false),"https://redawn.example");
        expect(Routes.origin("192.0.2.8:35888",false),"http://192.0.2.8:35888");
        expect(Routes.origin("192.0.2.8:443",false),"https://192.0.2.8");
        expect(Routes.origin("https://192.0.2.8:35888/gate/",false),"https://192.0.2.8:35888");
        for (String bad : new String[]{"file:///sdcard/test","http://a@b/","https://a/?sid=123","https://example.org:0","https://example.org:65536","https://example.org/other","https://foo/#frag","https://example.org\\@bad","http://192.168.2.8:8080:90","https://a:","https://127.1","http://127.0.0.1","http://0177.0.0.1"}) invalid(bad,false);
        for (String bad : new String[]{"https://gate.example.com","http://8.8.8.8","172.32.0.1","169.254.169.254","http://192.168.0.257","192.168.5.005"}) invalid(bad,true);
        String base="https://example.com";
        expect(Routes.same(base,"https://example.com:443/mirror"),true);
        expect(Routes.same(base,"https://example.com.evil.invalid/mirror"),false);
        expect(Routes.same(base,"http://example.com/mirror"),false);
        expect(Routes.same(base,"https://example.com@evil.com/mirror"),false);
        expect(Routes.same(base,"javascript:alert(1)"),false);
        expect(Routes.same(base,"https://example.com:44/mirror"),false);
        expect(Routes.wantLAN("auto", true, true,false),true);
        expect(Routes.wantLAN("auto", false, true,false),false);
        expect(Routes.wantLAN("auto", true, false, true),true);
        expect(Routes.wantLAN("auto", true, false, false),false);
        expect(Routes.wantLAN("auto", false, false, true),false);
        expect(Routes.wantLAN("lan", true, false,false),true);
        expect(Routes.wantLAN("relay", true, true,false),false);
        expect(Routes.matches("10.0.0.168","10.0.0.3",24),true);
        expect(Routes.matches("10.0.0.168","10.0.2.15",24),false);
        expect(Routes.matches("192.168.200.207","192.168.200.127",25),false);
        expect(Routes.matches("192.168.200.207","192.168.200.199",25),true);
        expect(Routes.matches("10.0.0.168","10.0.2.1",0),false);
        expect(Routes.matches("10.0.0.168","fe80::1",64),false);
        expect(Routes.origin("http://app.example.org:35888/mirror",false),"http://app.example.org:35888");
        invalid("https://0x7f000001",false);
        invalid("http://example.com:9999999999999999",false);
        expect(Routes.candidate("http://10.0.0.168:15000","192.168.8.53"),"http://192.168.8.53:15000");
        expect(Routes.candidate("","172.30.1.11"),"http://172.30.1.11:15000");
        expect(Routes.candidate("https://gate.local","10.0.0.14"),"");
        expect(Routes.candidate("https://192.168.8.4:1443","10.0.2.5"),"https://10.0.2.5:1443");
        for (String wrong : new String[]{"10.4.5.6:5561","10.4.5.6@other","127.0.0.1","192.0.2.66","169.254.169.254","224.0.0.10","10.32.1.260","192.168.4.1/path","172.16.1.1?xx","localhost","10.0.2.3#x"})
            expect(Routes.candidate("http://10.0.0.168:15000",wrong),"");
        Routes.Selector sel = new Routes.Selector();
        expect(sel.sample(false,true),"relay");
        expect(sel.sample(true,true),"relay");
        expect(sel.sample(false,true),"relay");
        expect(sel.sample(true,true),"relay");
        expect(sel.sample(true,true),"lan");
        expect(sel.sample(false,true),"lan");
        expect(sel.sample(false,true),"relay");
        expect(sel.sample(false,false),"relay");
        expect(sel.sample(false,false),"");
        expect(sel.sample(true,true),"lan");
        sel.reset();
        expect(sel.sample(false,true),"relay");
        AtomicBoolean wrong = new AtomicBoolean();
        HttpServer server=HttpServer.create(new InetSocketAddress("127.0.0.1",0),0);
        String address="http://127.0.0.1:"+server.getAddress().getPort();
        server.createContext("/api/access-status",x->{
            if(x.getRequestHeaders().containsKey("Cookie") || x.getRequestHeaders().containsKey("Authorization")) wrong.set(true);
            reply(x,200,"application/json; charset=utf-8","{\"ok\": true}\n");
        });
        server.createContext("/api/auth/challenge",x->{
            if(!"status=1".equals(x.getRequestURI().getQuery()))wrong.set(true);
            reply(x,200,"application/json","{\"setup_required\":false,\"captcha_enabled\":true,\"captcha_required\":false}");
        });
        server.start();
        try {
            expect(Routes.check(address,1200),true);
            expect(wrong.get(),false);
            server.removeContext("/api/auth/challenge");
            server.createContext("/api/auth/challenge",x->reply(x,200,"text/html","<title>CasaOS</title>"));
            expect(Routes.check(address,1200),false);
            server.removeContext("/api/access-status");
            server.createContext("/api/access-status",x->reply(x,200,"application/json","{\"gate\":1,\"ok\":true}"));
            expect(Routes.check(address,1200),true);
            server.removeContext("/api/access-status");
            server.createContext("/api/access-status",x->{x.getResponseHeaders().add("Location","/login");reply(x,302,"text/html","");});
            expect(Routes.check(address,1200),false);
        } finally {server.stop(0);}
        System.out.println(count+" checks passed");
    }
}
