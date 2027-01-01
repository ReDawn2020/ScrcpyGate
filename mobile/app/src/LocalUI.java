package io.redawn.gate;

import android.content.res.AssetManager;
import android.net.Uri;
import android.webkit.WebResourceRequest;
import android.webkit.WebResourceResponse;
import java.io.BufferedReader;
import java.io.ByteArrayInputStream;
import java.io.IOException;
import java.io.InputStream;
import java.io.InputStreamReader;
import java.nio.charset.StandardCharsets;
import java.util.HashMap;
import java.util.Map;

// Only serve immutable files explicitly listed in the build. The request URL is never a file name.
final class LocalUI {
    private final AssetManager assets;
    private final Map<String,String[]> table=new HashMap<>();
    LocalUI(AssetManager am) {
        assets=am;
        try (BufferedReader in=new BufferedReader(new InputStreamReader(am.open("ui/routes.tsv"),StandardCharsets.UTF_8))) {
            String line;
            while ((line=in.readLine())!=null) {
                String[] item=line.split("\\t");
                table.put(item[2],item);
            }
        } catch(IOException e){throw new IllegalStateException("应用资源不完整",e);}
    }
    WebResourceResponse open(String origin,WebResourceRequest req,boolean relay,boolean landscape) {
        Uri uri=req.getUrl();
        if(!"GET".equals(req.getMethod()) || !Routes.same(origin,uri.toString()))return null;
        String path=uri.getPath();
        if(path==null || path.indexOf('\\')>=0 || path.contains("/../") || path.contains("/./"))return null;
        boolean panel=path.equals("/alas/embed/proxy/client.html");
        String[] entry=table.get(path);
        InputStream stream;
        String mime;
        if(path.equals("/__rd/options.js")){
            String options="window.__rdOrientation="+landscape+";window.__rdForceRelay="+relay+";";
            stream=new ByteArrayInputStream(options.getBytes(StandardCharsets.UTF_8));
            mime="text/javascript";
        } else {
            if(entry==null)return null;
            mime=entry[1];
            if(mime.equals("text/html")&&!panel&&!req.isForMainFrame())return null;
            try{stream=assets.open("ui/"+entry[0],AssetManager.ACCESS_STREAMING);}
            catch(IOException e){return new WebResourceResponse("text/plain","UTF-8",500,"Missing asset",null,new ByteArrayInputStream(new byte[0]));}
        }
        Map<String,String> headers=new HashMap<>();
        headers.put("X-Content-Type-Options","nosniff");
        headers.put("Cache-Control","no-store");
        headers.put("Referrer-Policy","no-referrer");
        if(mime.equals("text/html")){
            String ws=origin.replaceFirst("^http","ws");
            headers.put("Content-Security-Policy","default-src 'self'; script-src 'self'"+(panel?" 'unsafe-eval'":"")+
                "; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; font-src 'self' data:; media-src 'self' blob:; "+
                "worker-src 'self' blob:; connect-src 'self' "+ws+"; frame-src 'self'; base-uri 'none'; object-src 'none'; "+
                "form-action 'self'; frame-ancestors "+(panel?"'self'":"'none'"));
        }
        return new WebResourceResponse(mime,mime.startsWith("text/")?"UTF-8":null,200,"OK",headers,stream);
    }
}
