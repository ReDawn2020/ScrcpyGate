using System.IO.Compression;
using System.Reflection;
using System.Text;
using Microsoft.Web.WebView2.Core;

internal sealed class LocalUi : IDisposable {
    static Stream Resource(string name) => Assembly.GetExecutingAssembly().GetManifestResourceStream(name)
        ?? throw new FileNotFoundException("缺少应用资源", name);

    public static string Read(string name) {
        using var reader=new StreamReader(Resource(name));
        return reader.ReadToEnd();
    }
    readonly ZipArchive pack=new(Resource("ui.zip"),ZipArchiveMode.Read);
    readonly Dictionary<string,(ZipArchiveEntry File,string Mime)> routes=new(StringComparer.Ordinal);
    public LocalUi() {
        using var reader=new StreamReader(pack.GetEntry("routes.tsv")!.Open());
        while(reader.ReadLine() is string line){
            var fields=line.Split('\t');
            routes.Add(fields[2],(pack.GetEntry(fields[0])!,fields[1]));
        }
    }

    public void Serve(CoreWebView2Environment env,CoreWebView2WebResourceRequestedEventArgs e,
                      string origin,bool relay) {
        var request=e.Request;
        if(request.Method!="GET" || !Wire.Same(origin,request.Uri)) return;
        var path=Uri.UnescapeDataString(new Uri(request.Uri).AbsolutePath);
        if(path.Contains('\\') || path.Contains("/../") || path.Contains("/./"))return;
        MemoryStream body;
        string mime;
        if(path=="/__rd/options.js"){
            mime="text/javascript";
            body=new MemoryStream(Encoding.UTF8.GetBytes("window.__rdOrientation=false;window.__rdForceRelay="+(relay?"true":"false")+";"));
        }else{
            if(!routes.TryGetValue(path,out var entry))return;
            mime=entry.Mime;
            using var stream=entry.File.Open();
            body=new MemoryStream((int)entry.File.Length);
            stream.CopyTo(body);
            body.Position=0;
        }
        string headers="Content-Type: "+mime+(mime.StartsWith("text/")?"; charset=utf-8":"")+
            "\r\nX-Content-Type-Options: nosniff\r\nCache-Control: no-store\r\nReferrer-Policy: no-referrer";
        if(mime=="text/html"){
            var panel=path=="/alas/embed/proxy/client.html";
            headers+="\r\nContent-Security-Policy: default-src 'self'; script-src 'self'"+(panel?" 'unsafe-eval'":"")+
                "; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; font-src 'self' data:; media-src 'self' blob:; "+
                "worker-src 'self' blob:; connect-src 'self' ws"+origin[4..]+"; frame-src 'self'; base-uri 'none'; "+
                "object-src 'none'; form-action 'self'; frame-ancestors "+(panel?"'self'":"'none'");
        }
        e.Response=env.CreateWebResourceResponse(body,200,"OK",headers);
    }
    public void Dispose()=>pack.Dispose();
}
