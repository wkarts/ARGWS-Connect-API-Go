package connect

import(
    "context"
    "os"
    "strings"
    "testing"
    "time"

    "github.com/google/uuid"
    amqp "github.com/rabbitmq/amqp091-go"
)

func TestRabbitRealPublisherConfirmReconnectAndMediaWake(t *testing.T){
    uri:=os.Getenv("CONNECT_TEST_RABBIT_URI")
    if uri==""{t.Skip("set CONNECT_TEST_RABBIT_URI for disposable broker fixture")}
    t.Setenv("RABBITMQ_URI",uri);t.Setenv("RABBITMQ_ENABLED","true");t.Setenv("RABBITMQ_AUTO_DECLARE","true")
    ctx,cancel:=context.WithTimeout(context.Background(),40*time.Second);defer cancel()
    consumer,e:=dialRabbitBounded(ctx,uri);if e!=nil{t.Fatal("connect Rabbit fixture",e)};defer consumer.Close()
    ch,e:=consumer.Channel();if e!=nil{t.Fatal(e)};defer ch.Close()
    instance:="fixture-"+strings.ReplaceAll(uuid.NewString(),"-","")
    eventName:="messages.upsert"
    queue:=instance+"."+eventName
    defer func(){_,_=ch.QueueDelete(queue,false,false,false);_ = ch.ExchangeDelete(instance,false,false)}()
    runtime:=&EventRuntime{}
    defer func(){if runtime.rabbit!=nil{_ = runtime.rabbit.Close()}}()
    for _,id:=range []string{"synthetic-one","synthetic-two"}{
        if e=runtime.rabbitPublish(ctx,instance,eventName,"{\"synthetic\":true}",id);e!=nil{t.Fatal("publish/confirm failed",e)}
        d,ok,e:=ch.Get(queue,true);if e!=nil||!ok||d.MessageId!=id||string(d.Body)!="{\"synthetic\":true}"{t.Fatal("confirmed event not delivered",e)}
        if e=runtime.rabbit.Close();e!=nil{t.Fatal(e)} // next publish must reconnect
    }
    // Broker-driven media wake is a hint with no media/message metadata.
    wake:=newMediaRabbitWake(uuid.NewString())
    defer ch.QueueDelete(wake.queue,false,false,false)
    wctx,stop:=context.WithCancel(ctx);defer stop()
    done:=make(chan struct{});go func(){wake.run(wctx,uri);close(done)}()
    // Initial connection wake then publish confirmed persistent notification.
    select{case <-wake.wake:case <-ctx.Done():t.Fatal("media wake connect timeout")}
    notifyWake(wake.notify)
    select{case <-wake.wake:case <-ctx.Done():t.Fatal("media broker notification did not wake worker")}
    stop()
    select{case <-done:case <-ctx.Done():t.Fatal("media broker did not stop")}
    // No queued bytes or customer payload: queue only contains wake signals.
    if d,ok,e:=ch.Get(wake.queue,true);e!=nil||ok&&string(d.Body)!="{\"wake\":1}"{t.Fatal("unexpected media queue payload")}
    _ = amqp.Persistent // ensure pinned client is linked in race fixture
}
