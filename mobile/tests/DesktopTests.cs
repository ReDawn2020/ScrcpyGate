using System.Net;
using System.Net.Http;
using System.Net.Sockets;
using System.Text;
using static Wire;
class Tests {
    static int checks=0;
    static void Eq<T>(T got,T want) { if(!object.Equals(got,want))throw new Exception($"Wanted {want} got {got}");checks++; }
    static async Task Main(){
        Eq(Parse("app.example.net",false),"https://app.example.net");
        Eq(Parse("192.0.2.155:35888",false),"http://192.0.2.155:35888");
        Eq(Parse("http://gate.example.net:7100/mirror",false),"http://gate.example.net:7100");
        Eq(Parse("192.168.8.4:5000",true),"http://192.168.8.4:5000");
        Eq(Parse("arpi.local:15000",true),"http://arpi.local:15000");
        foreach(string v in new[]{"https://invalid/@x","https://127.1","http://a@b.local","http://192.0.2.5","http://192.168.0.9:8000/path","file:///C:/Users","10.0.0.1?key=test","h.example.org","http://10.0.0.0:98000","10.0.0.2/#secret","http://10.0.0.1:","10.4.3.004"}){
            try{ Parse(v,true);throw new Exception("accepted "+v); }catch(FormatException){checks++;}
        }
        Eq(Learned("http://10.0.0.168:15000","192.168.3.77"),"http://192.168.3.77:15000");
        Eq(Learned("http://10.0.0.168:15000","10.1.2.3:445"),"");
        Eq(Learned("https://gate.local","10.1.2.3"),"");
        Eq(Learned("","127.0.0.1"),"");
        Eq(Candidate("10.2.3.1","10.2.3.4",24),true);
        Eq(Candidate("10.2.3.1","10.2.2.4",24),false);
        var s=new Choice();
        Eq(s.Next("relay"),"relay");Eq(s.Next("lan"),"relay");Eq(s.Next("lan"),"lan");
        Eq(s.Next("relay"),"lan");Eq(s.Next("lan"),"lan");Eq(s.Next("relay"),"lan");Eq(s.Next("relay"),"relay");
        Eq(Same("https://test.example","https://test.example/a"),true);
        Eq(Same("https://test.example","https://test.example.evil/a"),false);
        Eq(Same("https://test.example","https://test.example@other.test"),false);
        Eq(Same("https://test.example","file:///a"),false);
        var listener=new TcpListener(IPAddress.Loopback,0);listener.Start();
        var server=Task.Run(async()=>{
          foreach(var item in new[]{("application/json","{\"ok\":true}"),("application/json","{\"setup_required\":false,\"captcha_enabled\":true,\"captcha_required\":false}"),("text/html","<title>Portal</title>"),("application/json","{\"gate\":1,\"ok\":true}")}){
             using var client=await listener.AcceptTcpClientAsync();
             using var stream=client.GetStream();
             using var reader=new StreamReader(stream);
             string? line;
             while(!string.IsNullOrEmpty(line=await reader.ReadLineAsync()))
                if(line.StartsWith("Cookie:")||line.StartsWith("Authorization:"))throw new Exception("leaked session");
             var bytes=Encoding.ASCII.GetBytes($"HTTP/1.1 200 OK\r\nContent-Type: {item.Item1}\r\nContent-Length: {item.Item2.Length}\r\nConnection: close\r\n\r\n{item.Item2}");
             await stream.WriteAsync(bytes);
          }
        });
        string host="http://"+listener.LocalEndpoint;
        Eq(await Check(host,2000),true);Eq(await Check(host,2000),false);Eq(await Check(host,2000),true);
        await server.WaitAsync(TimeSpan.FromSeconds(4));listener.Stop();
        Console.WriteLine($"{checks} Windows checks passed");
    }
}
