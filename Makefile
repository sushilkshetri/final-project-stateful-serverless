# One command per step. README.md shows the order.

.PHONY: help deps test test-dynamo deploy-stateless deploy-stateful test1 test2 test3 run-all smoke collect analyze teardown

help:
	@echo "make deps                 Go modules (go mod tidy) and Python packages"
	@echo "make test                 gofmt check, go vet and go test -race (what CI runs)"
	@echo "make test-dynamo          the DynamoDB tests, against DynamoDB Local in Docker"
	@echo "make deploy-stateless     build and deploy the stateless side"
	@echo "make deploy-stateful      build and deploy the stateful side (MAX_BATCH=1 for save-every mode)"
	@echo "make test1 SIDE=<stateless|stateful>   test 1: counter (LABEL=name to keep a variant apart)"
	@echo "make test2 SIDE=<stateless|stateful>   test 2: booking"
	@echo "make test3 SIDE=<stateless|stateful>   test 3: many objects"
	@echo "make run-all              every test on both sides, then collect and analyze (scripts/run_all.sh)"
	@echo "make smoke                one short run of each test on both sides, to check everything works"
	@echo "make collect              pull CloudWatch numbers, 5 minutes after the last run"
	@echo "make analyze              summary tables and charts"
	@echo "make teardown             remove everything from AWS"

deps:
	go mod tidy
	python3 -m pip install -r requirements.txt

test:
	@test -z "$$(gofmt -l .)" || (echo "gofmt needed on:"; gofmt -l .; exit 1)
	go vet ./...
	go test -race ./...

test-dynamo:
	docker run -d --rm --name dynamodb-local -p 8000:8000 amazon/dynamodb-local
	sleep 3
	DYNAMO_ENDPOINT=http://localhost:8000 go test -count=1 -run Dynamo -v ./stateless/db ./stateful/objects; \
		status=$$?; docker stop dynamodb-local; exit $$status

deploy-stateless:
	./scripts/deploy.sh stateless

deploy-stateful:
	./scripts/deploy.sh stateful

test1:
	./loadtest/test1_counter.sh $(SIDE) $(LABEL)

test2:
	./loadtest/test2_booking.sh $(SIDE) $(LABEL)

test3:
	./loadtest/test3_many.sh $(SIDE) $(LABEL)

run-all:
	./scripts/run_all.sh

smoke:
	SMOKE=1 ./scripts/run_all.sh

collect:
	python3 experiments/scripts/collect_cloudwatch.py

analyze:
	python3 experiments/analysis/analyze.py

teardown:
	./scripts/teardown.sh
