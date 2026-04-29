package main

import (
	"context"
	"io"
	"log"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"

	simpb "astro-sim/proto/sim/v1"
)

func main() {
	conn, err := grpc.Dial("localhost:50051", grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		log.Fatalf("dial: %v", err)
	}
	defer conn.Close()

	client := simpb.NewSimulationServiceClient(conn)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	stream, err := client.Connect(ctx)
	if err != nil {
		log.Fatalf("connect stream: %v", err)
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			msg, err := stream.Recv()
			if err == io.EOF {
				log.Println("server closed stream")
				return
			}
			if err != nil {
				log.Printf("recv error: %v", err)
				return
			}
			log.Printf("server message: %T", msg.Event)
		}
	}()

	send := func(cmd *simpb.ClientCommand) {
		if err := stream.Send(cmd); err != nil {
			log.Fatalf("send: %v", err)
		}
	}

	send(&simpb.ClientCommand{
		RequestId: "req-1",
		Command: &simpb.ClientCommand_CreateSession{
			CreateSession: &simpb.CreateSessionCommand{
				Settings: &simpb.Settings{
					Dt:              0.01,
					StateHz:         30,
					G:               1,
					Softening:       0.001,
					Integrator:      simpb.Integrator_INTEGRATOR_VELOCITY_VERLET,
					CollisionPolicy: simpb.CollisionPolicy_COLLISION_POLICY_MERGE,
				},
				InitialBodies: []*simpb.Body{
					{Id: "sun", Mass: 1000, Radius: 10, Pos: &simpb.Vec2{X: 0, Y: 0}},
					{Id: "planet", Mass: 1, Radius: 1, Pos: &simpb.Vec2{X: 100, Y: 0}, Vel: &simpb.Vec2{X: 0, Y: 3}},
				},
			},
		},
	})

	send(&simpb.ClientCommand{
		RequestId: "req-2",
		Command:   &simpb.ClientCommand_Start{Start: &simpb.StartCommand{}},
	})

	time.Sleep(1 * time.Second)

	_ = stream.CloseSend()
	<-done
}
